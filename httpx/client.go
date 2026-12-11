package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/codec"
	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/resilience"
	"github.com/zakotixera/tix-shared/telemetry"
)

const defaultMaxBodyBytes int64 = 8 << 20 // 8 MiB

// Signer mutates an outbound request (query parameters, headers, signature digests)
// immediately prior to wire transmission.
type Signer interface {
	Sign(ctx context.Context, req *http.Request, body []byte) error
}

// SignerFunc adapts a function to Signer.
type SignerFunc func(ctx context.Context, req *http.Request, body []byte) error

func (f SignerFunc) Sign(ctx context.Context, req *http.Request, body []byte) error {
	return f(ctx, req, body)
}

// Request describes a single outbound platform or node HTTP call.
type Request struct {
	Method        string
	URL           string
	Query         url.Values
	Headers       map[string]string
	Body          []byte
	JSONBody      any
	FormBody      any
	Session       *SessionJar
	Profile       *DeviceProfile
	Signer        Signer
	PropagateMeta bool
}

// Response captures a bounded, decoded HTTP response together with timing telemetry
// and satisfies codec.HTTPResponse directly for anti-corruption envelope unwrapping.
type Response struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	SentAt     time.Time
	ReceivedAt time.Time
	RTT        time.Duration
}

func (r *Response) HTTPStatusCode() int                         { return r.StatusCode }
func (r *Response) HTTPHeaders() http.Header                    { return r.Headers }
func (r *Response) HTTPBody() []byte                            { return r.Body }
func (r *Response) HTTPTimings() (sentAt, receivedAt time.Time) { return r.SentAt, r.ReceivedAt }

// ClientOptions configures an httpx.Client.
type ClientOptions struct {
	Platform     string
	HTTPClient   *http.Client
	DefaultJar   *SessionJar
	Profile      DeviceProfile
	Signer       Signer
	Breaker      *resilience.Breaker
	Limiter      *resilience.Limiter
	Retry        *resilience.RetryPolicy
	Clock        clock.Clock
	Telemetry    telemetry.Provider
	MaxBodyBytes int64
}

// Client wraps net/http with adapter ergonomics, session management, resilience, and telemetry.
type Client struct {
	opts    ClientOptions
	httpCli *http.Client
	clk     clock.Clock
	tracer  telemetry.Tracer
	reqCnt  telemetry.Counter
	rttHist telemetry.Histogram
}

// NewClient constructs an httpx.Client.
func NewClient(opts ClientOptions) *Client {
	clk := opts.Clock
	if clk == nil {
		clk = clock.Real()
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = defaultMaxBodyBytes
	}
	tp := opts.Telemetry
	if tp == nil {
		tp = telemetry.NoopProvider()
	}
	scope := "httpx"
	if opts.Platform != "" {
		scope = "httpx." + opts.Platform
	}
	meter := tp.Meter(scope)
	return &Client{
		opts:    opts,
		httpCli: hc,
		clk:     clk,
		tracer:  tp.Tracer(scope),
		reqCnt:  meter.Counter("requests_total"),
		rttHist: meter.Histogram("rtt_ms"),
	}
}

// Do executes req through the configured rate limiter, retry loop, circuit breaker,
// signer, session jar, and response size guard.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	bodyBytes := req.Body
	contentType := ""
	if req.JSONBody != nil {
		encoded, err := codec.MarshalJSONNoEscape(req.JSONBody)
		if err != nil {
			return nil, errx.Wrap(err, errx.CodeInvalidArgument, "httpx: marshal JSON request body")
		}
		bodyBytes = encoded
		contentType = "application/json"
	} else if req.FormBody != nil {
		encoded, err := codec.MarshalForm(req.FormBody)
		if err != nil {
			return nil, errx.Wrap(err, errx.CodeInvalidArgument, "httpx: marshal form request body")
		}
		bodyBytes = encoded
		contentType = "application/x-www-form-urlencoded"
	}

	policy := resilience.RetryPolicy{MaxAttempts: 1}
	if c.opts.Retry != nil {
		policy = *c.opts.Retry
	}

	return resilience.Retry(ctx, c.clk, policy, func(attemptCtx context.Context, _ int) (*Response, error) {
		if c.opts.Limiter != nil {
			if err := c.opts.Limiter.Wait(attemptCtx); err != nil {
				return nil, err
			}
		}

		var resp *Response
		runOnce := func() error {
			var err error
			resp, err = c.doSingle(attemptCtx, req, bodyBytes, contentType)
			return err
		}

		if c.opts.Breaker != nil {
			if err := c.opts.Breaker.Execute(runOnce); err != nil {
				return nil, err
			}
			return resp, nil
		}
		if err := runOnce(); err != nil {
			return nil, err
		}
		return resp, nil
	})
}

func (c *Client) doSingle(ctx context.Context, spec Request, bodyBytes []byte, contentType string) (*Response, error) {
	method := spec.Method
	if method == "" {
		method = http.MethodGet
	}

	parsedURL, err := url.Parse(spec.URL)
	if err != nil {
		return nil, errx.Wrap(err, errx.CodeInvalidArgument, "httpx: invalid request URL")
	}
	if len(spec.Query) > 0 {
		q := parsedURL.Query()
		for k, vals := range spec.Query {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
		parsedURL.RawQuery = q.Encode()
	}

	ctx, span := c.tracer.Start(ctx, method+" "+parsedURL.Host+parsedURL.Path)
	defer span.End()

	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), bodyReader)
	if err != nil {
		span.RecordError(err)
		return nil, errx.Wrap(err, errx.CodeInvalidArgument, "httpx: build request")
	}

	if contentType != "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	for k, v := range spec.Headers {
		httpReq.Header.Set(k, v)
	}

	prof := c.opts.Profile
	if spec.Profile != nil {
		prof = *spec.Profile
	}
	prof.Apply(httpReq)

	if spec.PropagateMeta {
		ctxmeta.InjectHeaders(ctxmeta.From(ctx), httpReq.Header)
	}

	jar := spec.Session
	if jar == nil {
		jar = c.opts.DefaultJar
	}
	if jar != nil {
		for _, ck := range jar.Cookies(httpReq.URL) {
			httpReq.AddCookie(ck)
		}
	}

	signer := spec.Signer
	if signer == nil {
		signer = c.opts.Signer
	}
	if signer != nil {
		if signErr := signer.Sign(ctx, httpReq, bodyBytes); signErr != nil {
			span.RecordError(signErr)
			return nil, signErr
		}
	}

	sentAt := c.clk.Now()
	rawResp, err := c.httpCli.Do(httpReq)
	recvAt := c.clk.Now()
	rtt := recvAt.Sub(sentAt)

	c.rttHist.Record(float64(rtt.Milliseconds()), telemetry.KV("method", method))

	if err != nil {
		span.RecordError(err)
		c.reqCnt.Add(1, telemetry.KV("status", "transport_err"))
		if ctx.Err() != nil {
			return nil, errx.FromContext(ctx.Err()).WithPlatform(c.opts.Platform, "")
		}
		return nil, errx.Wrap(err, errx.CodeUnavailable, "httpx: transport error").WithPlatform(c.opts.Platform, "")
	}
	defer rawResp.Body.Close()

	if jar != nil {
		if setCookies := rawResp.Cookies(); len(setCookies) > 0 {
			jar.SetCookies(httpReq.URL, setCookies)
		}
	}

	limited := io.LimitReader(rawResp.Body, c.opts.MaxBodyBytes+1)
	respBody, err := io.ReadAll(limited)
	if err != nil {
		span.RecordError(err)
		return nil, errx.Wrap(err, errx.CodeUnavailable, "httpx: read response body")
	}
	if int64(len(respBody)) > c.opts.MaxBodyBytes {
		return nil, errx.Errorf(errx.CodePlatformRejected, "httpx: response exceeded %d byte safety limit", c.opts.MaxBodyBytes)
	}
	if ce := rawResp.Header.Get("Content-Encoding"); ce != "" {
		decodedBody, decErr := codec.DecompressHTTPBody(ce, respBody, c.opts.MaxBodyBytes)
		if decErr != nil {
			span.RecordError(decErr)
			return nil, decErr
		}
		respBody = decodedBody
	}

	c.reqCnt.Add(1, telemetry.KV("status", fmt.Sprintf("%d", rawResp.StatusCode)))

	out := &Response{
		StatusCode: rawResp.StatusCode,
		Headers:    rawResp.Header.Clone(),
		Body:       respBody,
		SentAt:     sentAt,
		ReceivedAt: recvAt,
		RTT:        rtt,
	}

	if rawResp.StatusCode == http.StatusTooManyRequests {
		return out, errx.New(errx.CodeRateLimited, "upstream HTTP 429 rate limited").WithPlatform(c.opts.Platform, "HTTP_429")
	}
	if rawResp.StatusCode >= 500 {
		return out, errx.Errorf(errx.CodeUnavailable, "upstream HTTP %d", rawResp.StatusCode).WithPlatform(c.opts.Platform, fmt.Sprintf("HTTP_%d", rawResp.StatusCode))
	}
	return out, nil
}

// DoJSON executes req via cli and decodes the JSON response body into T.
func DoJSON[T any](ctx context.Context, cli *Client, req Request) (T, *Response, error) {
	var zero T
	if req.Headers == nil {
		req.Headers = map[string]string{"Accept": "application/json"}
	} else if _, ok := req.Headers["Accept"]; !ok {
		req.Headers["Accept"] = "application/json"
	}
	resp, err := cli.Do(ctx, req)
	if err != nil {
		return zero, resp, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return zero, resp, errx.Errorf(errx.CodePlatformRejected, "unexpected HTTP status %d", resp.StatusCode).
			WithPlatform(cli.opts.Platform, fmt.Sprintf("HTTP_%d", resp.StatusCode))
	}
	var parsed T
	if err := json.Unmarshal(resp.Body, &parsed); err != nil {
		return zero, resp, errx.Wrap(err, errx.CodeInternal, "httpx: decode JSON response")
	}
	return parsed, resp, nil
}
