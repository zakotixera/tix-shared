package codec

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// HTTPResponse abstracts an upstream HTTP exchange (satisfied directly by *httpx.Response
// and RawHTTPResponse) so codec remains transport-independent in Layer 1.
type HTTPResponse interface {
	HTTPStatusCode() int
	HTTPHeaders() http.Header
	HTTPBody() []byte
	HTTPTimings() (sentAt, receivedAt time.Time)
}

// RawHTTPResponse is a plain value carrier implementing HTTPResponse for standalone tests
// or non-httpx callers.
type RawHTTPResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	SentAt     time.Time
	ReceivedAt time.Time
}

func (r RawHTTPResponse) HTTPStatusCode() int                         { return r.StatusCode }
func (r RawHTTPResponse) HTTPHeaders() http.Header                    { return r.Headers }
func (r RawHTTPResponse) HTTPBody() []byte                            { return r.Body }
func (r RawHTTPResponse) HTTPTimings() (sentAt, receivedAt time.Time) { return r.SentAt, r.ReceivedAt }

// RawEnvelope normalizes the diverse top-level JSON wrappers returned across
// Chinese and global ticket/shop/IM platforms ({code, errno, errcode, status, msg, message, errmsg, data, result}).
type RawEnvelope struct {
	Code    *FlexString     `json:"code"`
	Errno   *FlexString     `json:"errno"`
	Errcode *FlexString     `json:"errcode"`
	Errtag  *FlexInt64      `json:"errtag"`
	Status  *FlexString     `json:"status"`
	Msg     FlexString      `json:"msg"`
	Message FlexString      `json:"message"`
	ErrMsg  FlexString      `json:"err_msg"`
	Errmsg  FlexString      `json:"errmsg"`
	Data    json.RawMessage `json:"data"`
	Result  json.RawMessage `json:"result"`
}

// EffectiveCode returns the first populated upstream business status code.
func (e RawEnvelope) EffectiveCode() string {
	for _, ptr := range []*FlexString{e.Code, e.Errno, e.Errcode, e.Status} {
		if ptr != nil && strings.TrimSpace(ptr.String()) != "" {
			return strings.TrimSpace(ptr.String())
		}
	}
	return ""
}

// EffectiveMessage returns the first non-empty upstream human/diagnostic message.
func (e RawEnvelope) EffectiveMessage() string {
	for _, m := range []FlexString{e.Message, e.Msg, e.ErrMsg, e.Errmsg} {
		if s := strings.TrimSpace(m.String()); s != "" {
			return s
		}
	}
	return ""
}

// Payload returns Data if present, falling back to Result.
func (e RawEnvelope) Payload() json.RawMessage {
	if len(e.Data) > 0 && !isNullBytes(e.Data) {
		return e.Data
	}
	return e.Result
}

func isNullBytes(b []byte) bool {
	s := strings.TrimSpace(string(b))
	return s == "" || s == "null"
}

// HeaderRule intercepts upstream risk, rate-limit, or trace headers (such as
// `x-bili-gaia-vvoucher` or `Retry-After`) before body evaluation.
type HeaderRule struct {
	Header      string
	Contains    string
	TargetCode  errx.Code
	Retry       errx.RetryClass
	Message     string
	CaptureMeta string
}

// CodeRule maps an upstream business code (or message keyword fallback) into a
// canonical domain *errx.Error without leaking vendor error strings into core logic.
type CodeRule struct {
	UpstreamCodes []string
	MessageSubstr string
	HTTPStatus    int
	TargetCode    errx.Code
	Retry         errx.RetryClass
	RetryAfter    time.Duration
	CanonicalMsg  string
}

// CodeBook translates raw upstream HTTP responses and JSON envelopes for one platform
// into clean domain payloads or normalized *errx.Error values (anti-corruption boundary).
type CodeBook struct {
	Platform     string
	SuccessCodes []string
	HeaderRules  []HeaderRule
	CodeRules    []CodeRule
	Drift        *DriftCollector
}

// NewCodeBook constructs a platform CodeBook (defaulting SuccessCodes to {"0", "200", "ok", "OK", "success", "SUCCESS", ""}).
func NewCodeBook(platform string, drift *DriftCollector) *CodeBook {
	return &CodeBook{
		Platform:     platform,
		SuccessCodes: []string{"0", "200", "ok", "OK", "success", "SUCCESS", ""},
		Drift:        drift,
	}
}

// AddHeaderRule appends a response header interception rule.
func (cb *CodeBook) AddHeaderRule(r HeaderRule) *CodeBook {
	cb.HeaderRules = append(cb.HeaderRules, r)
	return cb
}

// AddRule appends a business code / message translation rule.
func (cb *CodeBook) AddRule(r CodeRule) *CodeBook {
	cb.CodeRules = append(cb.CodeRules, r)
	return cb
}

// UnwrapEnvelope inspects response headers, parses the top-level JSON envelope,
// translates any upstream business/risk error into *errx.Error, and decodes the
// inner data payload into DomainDTO on success.
func UnwrapEnvelope[DomainDTO any](cb *CodeBook, endpoint string, resp HTTPResponse) (DomainDTO, error) {
	var zero DomainDTO
	if isNilHTTPResponse(resp) {
		return zero, errx.New(errx.CodeUnavailable, "codec: nil upstream HTTP response")
	}

	headers := resp.HTTPHeaders()
	statusCode := resp.HTTPStatusCode()
	body := resp.HTTPBody()

	if hdrErr := cb.evaluateHeaders(endpoint, headers); hdrErr != nil {
		return zero, hdrErr
	}

	var env RawEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		if statusCode == http.StatusForbidden || statusCode == http.StatusPreconditionFailed {
			return zero, errx.New(errx.CodeProxyBlocked, "upstream WAF/CDN non-JSON block response").
				WithPlatform(cb.Platform, http.StatusText(statusCode)).
				WithOp(endpoint)
		}
		return zero, errx.Wrap(err, errx.CodePlatformRejected, "codec: malformed upstream JSON envelope").
			WithPlatform(cb.Platform, "").
			WithOp(endpoint)
	}

	upCode := env.EffectiveCode()
	if !cb.isSuccess(statusCode, upCode) {
		return zero, cb.translateError(endpoint, statusCode, upCode, env.EffectiveMessage())
	}

	payload := env.Payload()
	if len(payload) == 0 || isNullBytes(payload) {
		return zero, nil
	}
	var out DomainDTO
	if decodeErr := json.Unmarshal(payload, &out); decodeErr != nil {
		return zero, errx.Wrap(decodeErr, errx.CodeInternal, "codec: failed to decode upstream data payload").
			WithPlatform(cb.Platform, upCode).
			WithOp(endpoint)
	}
	return out, nil
}

func (cb *CodeBook) evaluateHeaders(endpoint string, h http.Header) *errx.Error {
	if h == nil {
		return nil
	}
	for _, rule := range cb.HeaderRules {
		val := strings.TrimSpace(h.Get(rule.Header))
		if val == "" {
			continue
		}
		if rule.Contains != "" && !strings.Contains(strings.ToLower(val), strings.ToLower(rule.Contains)) {
			continue
		}
		msg := rule.Message
		if msg == "" {
			msg = "upstream header triggered protection rule"
		}
		e := errx.New(rule.TargetCode, msg).
			WithPlatform(cb.Platform, "HEADER:"+rule.Header).
			WithOp(endpoint)
		if rule.Retry != "" {
			e = e.WithRetry(rule.Retry)
		}
		if rule.CaptureMeta != "" {
			e = e.WithMeta(rule.CaptureMeta, val)
		}
		if cb.Drift != nil {
			cb.Drift.Record(DriftAnomaly{
				Platform: cb.Platform,
				Endpoint: endpoint,
				Kind:     DriftRiskHeaderIntercept,
				Field:    rule.Header,
				Detail:   string(rule.TargetCode),
			})
		}
		return e
	}
	return nil
}

func (cb *CodeBook) isSuccess(httpStatus int, upstreamCode string) bool {
	if httpStatus < 200 || httpStatus >= 300 {
		return false
	}
	for _, okCode := range cb.SuccessCodes {
		if upstreamCode == okCode {
			return true
		}
	}
	return false
}

func (cb *CodeBook) translateError(endpoint string, httpStatus int, upCode, upMsg string) *errx.Error {
	lowerMsg := strings.ToLower(upMsg)
	for _, r := range cb.CodeRules {
		codeMatched := false
		for _, cand := range r.UpstreamCodes {
			if cand != "" && cand == upCode {
				codeMatched = true
				break
			}
		}
		msgMatched := r.MessageSubstr != "" && strings.Contains(lowerMsg, strings.ToLower(r.MessageSubstr))
		statusMatched := r.HTTPStatus > 0 && r.HTTPStatus == httpStatus

		if codeMatched || msgMatched || statusMatched {
			msg := r.CanonicalMsg
			if msg == "" {
				msg = upMsg
			}
			if msg == "" {
				msg = "upstream platform rejected request"
			}
			e := errx.New(r.TargetCode, msg).
				WithPlatform(cb.Platform, upCode).
				WithOp(endpoint)
			if r.Retry != "" {
				e = e.WithRetry(r.Retry)
			}
			if r.RetryAfter > 0 {
				e = e.WithRetryAfter(r.RetryAfter)
			}
			if upMsg != "" {
				e = e.WithMeta("upstream_msg", upMsg)
			}
			return e
		}
	}

	if cb.Drift != nil {
		cb.Drift.Record(DriftAnomaly{
			Platform: cb.Platform,
			Endpoint: endpoint,
			Kind:     DriftUnknownBusinessCode,
			Field:    "code",
			RawValue: upCode,
			Detail:   upMsg,
		})
	}
	msg := upMsg
	if msg == "" {
		msg = "unclassified upstream platform error"
	}
	return errx.New(errx.CodePlatformRejected, msg).
		WithPlatform(cb.Platform, upCode).
		WithOp(endpoint)
}

// ExtractServerClockSample parses the standard HTTP `Date` response header along
// with local send/receive timestamps into a clock.Sample so passive catalog/prepare
// traffic continuously calibrates clock.SyncedClock.
func ExtractServerClockSample(resp HTTPResponse) (clock.Sample, bool) {
	if isNilHTTPResponse(resp) {
		return clock.Sample{}, false
	}
	headers := resp.HTTPHeaders()
	sentAt, recvAt := resp.HTTPTimings()
	if headers == nil || sentAt.IsZero() || recvAt.IsZero() {
		return clock.Sample{}, false
	}
	rawDate := strings.TrimSpace(headers.Get("Date"))
	if rawDate == "" {
		return clock.Sample{}, false
	}
	serverTime, err := http.ParseTime(rawDate)
	if err != nil {
		return clock.Sample{}, false
	}
	rtt := recvAt.Sub(sentAt)
	if rtt < 0 {
		rtt = 0
	}
	midpoint := sentAt.Add(rtt / 2)
	return clock.Sample{
		LocalSend:  sentAt,
		ServerTime: serverTime.UTC(),
		LocalRecv:  recvAt,
		RTT:        rtt,
		Offset:     serverTime.UTC().Sub(midpoint),
	}, true
}

func isNilHTTPResponse(resp HTTPResponse) bool {
	if resp == nil {
		return true
	}
	rv := reflect.ValueOf(resp)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}
