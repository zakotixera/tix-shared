package codec

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/money"
)

func TestJSONNoEscapeStrictAndCanonicalJSON(t *testing.T) {
	payload := map[string]any{
		"z_url": "https://pay.bilibili.com/cashier?a=1&b=2",
		"a_num": 42,
		"m_nested": map[string]any{
			"k2": "v2",
			"k1": "v1",
		},
	}

	raw, err := MarshalJSONNoEscape(payload)
	if err != nil {
		t.Fatalf("MarshalJSONNoEscape: %v", err)
	}
	if strings.Contains(string(raw), `\u0026`) {
		t.Fatalf("expected unescaped '&' in cashier URL, got %s", string(raw))
	}

	canon, err := MarshalCanonicalJSON(payload)
	if err != nil {
		t.Fatalf("MarshalCanonicalJSON: %v", err)
	}
	wantCanon := `{"a_num":42,"m_nested":{"k1":"v1","k2":"v2"},"z_url":"https://pay.bilibili.com/cashier?a=1&b=2"}`
	if string(canon) != wantCanon {
		t.Fatalf("canonical JSON = %s, want %s", string(canon), wantCanon)
	}

	type strictCfg struct {
		Host string `json:"host"`
	}
	if _, strictErr := UnmarshalStrict[strictCfg]([]byte(`{"host":"ok","typo_field":1}`)); !errx.IsCode(strictErr, errx.CodeInvalidArgument) {
		t.Fatalf("expected StrictJSON unknown-field error, got %v", strictErr)
	}
}

func TestFormEncodingCompressionAndNDJSON(t *testing.T) {
	type wbiQuery struct {
		ProjectID int64  `form:"project_id"`
		ScreenID  int64  `form:"screen_id"`
		Count     int    `form:"count"`
		EmptyOpt  string `form:"empty_opt,omitempty"`
		Ignored   string `form:"-"`
	}
	in := wbiQuery{ProjectID: 1006027, ScreenID: 1029409, Count: 2, Ignored: "secret"}
	encodedForm, err := MarshalForm(in)
	if err != nil {
		t.Fatalf("MarshalForm: %v", err)
	}
	if string(encodedForm) != "count=2&project_id=1006027&screen_id=1029409" {
		t.Fatalf("MarshalForm = %q", string(encodedForm))
	}

	var decoded wbiQuery
	if unmarshalErr := Form.Unmarshal(encodedForm, &decoded); unmarshalErr != nil {
		t.Fatalf("Form.Unmarshal: %v", unmarshalErr)
	}
	if decoded.ProjectID != 1006027 || decoded.Count != 2 {
		t.Fatalf("decoded form mismatch: %+v", decoded)
	}

	// Gzip + Zlib compression & zip-bomb bounded HTTP decompression.
	plain := []byte(`{"code":0,"data":{"stock":88}}`)
	gz, err := CompressGzip(plain)
	if err != nil {
		t.Fatalf("CompressGzip: %v", err)
	}
	ungz, err := DecompressHTTPBody("gzip", gz, 1024)
	if err != nil || !bytes.Equal(ungz, plain) {
		t.Fatalf("DecompressHTTPBody(gzip) failed: %v", err)
	}
	if _, bombErr := DecompressHTTPBody("gzip", gz, 10); !errx.IsCode(bombErr, errx.CodePlatformRejected) {
		t.Fatalf("expected size limit rejection on small maxBytes, got %v", bombErr)
	}

	zl, err := CompressZlib(plain)
	if err != nil {
		t.Fatalf("CompressZlib: %v", err)
	}
	unzl, err := DecompressHTTPBody("deflate", zl, 1024)
	if err != nil || !bytes.Equal(unzl, plain) {
		t.Fatalf("DecompressHTTPBody(deflate/zlib) failed: %v", err)
	}

	// Streaming NDJSON round-trip.
	var ndBuf bytes.Buffer
	enc := NewNDJSONEncoder[wbiQuery](&ndBuf)
	_ = enc.Encode(wbiQuery{ProjectID: 1, Count: 1})
	_ = enc.Encode(wbiQuery{ProjectID: 2, Count: 3})

	records, err := DecodeNDJSON[wbiQuery](&ndBuf)
	if err != nil || len(records) != 2 || records[1].ProjectID != 2 {
		t.Fatalf("DecodeNDJSON mismatch: %+v err=%v", records, err)
	}
}

func TestFlexTypesAbsorbUpstreamQuirks(t *testing.T) {
	type buyerItem struct {
		ID   FlexString `json:"id"`
		Name string     `json:"name"`
	}
	type extraDetail struct {
		Seat string `json:"seat"`
	}
	type quirkyUpstream struct {
		ProjectID FlexString                `json:"project_id"`
		SKUCount  FlexInt64                 `json:"sku_count"`
		HotSale   FlexBool                  `json:"hot_sale"`
		SaleStart FlexTime                  `json:"sale_start"`
		Extra     FlexObject[extraDetail]   `json:"extra"`
		Tags      FlexSlice[string]         `json:"tags"`
		Buyers    EmbeddedJSON[[]buyerItem] `json:"buyer_info"`
	}

	raw := `{
		"project_id": 1006027,
		"sku_count": "12",
		"hot_sale": "1",
		"sale_start": "2026-10-01 20:00:00",
		"extra": [],
		"tags": "vip-only",
		"buyer_info": "[{\"id\":991,\"name\":\"Tomori\"}]"
	}`

	var got quirkyUpstream
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("Unmarshal quirky upstream payload failed: %v", err)
	}
	if got.ProjectID.String() != "1006027" || got.SKUCount.Int64() != 12 || !got.HotSale.Bool() {
		t.Fatalf("unexpected coerced primitives: %+v", got)
	}
	wantUTC := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	if !got.SaleStart.Time.Equal(wantUTC) {
		t.Fatalf("FlexTime = %v, want %v", got.SaleStart.Time, wantUTC)
	}
	if got.Extra.Valid {
		t.Fatalf("expected PHP empty array [] to set FlexObject.Valid=false")
	}
	if len(got.Tags) != 1 || got.Tags[0] != "vip-only" {
		t.Fatalf("expected single string coerced into FlexSlice, got %+v", got.Tags)
	}
	if !got.Buyers.Valid || len(got.Buyers.Val) != 1 || got.Buyers.Val[0].ID.String() != "991" {
		t.Fatalf("EmbeddedJSON failed: %+v", got.Buyers)
	}

	m, err := ParseDecimalMoney("¥1,280.50", money.CNY)
	if err != nil || m.Amount != 128050 {
		t.Fatalf("ParseDecimalMoney = %+v, err=%v", m, err)
	}
}

func TestCodeBookRiskHeaderErrorMappingAndDriftDetection(t *testing.T) {
	drift := NewDriftCollector(32, nil)
	cb := NewCodeBook("bilishow", drift).
		AddHeaderRule(HeaderRule{
			Header:      "X-Bili-Gaia-Vvoucher",
			TargetCode:  errx.CodeChallengeRequired,
			Retry:       errx.RetrySolveChallenge,
			Message:     "gaia risk voucher verification required",
			CaptureMeta: "gaia_vvoucher",
		}).
		AddRule(CodeRule{
			UpstreamCodes: []string{"100009", "209001"},
			TargetCode:    errx.CodeStockOut,
			Retry:         errx.RetryBackoff,
			RetryAfter:    300 * time.Millisecond,
			CanonicalMsg:  "selected ticket tier is currently out of stock",
		})

	type prepDTO struct {
		Token string `json:"token"`
	}

	riskHdr := make(http.Header)
	riskHdr.Set("X-Bili-Gaia-Vvoucher", "voucher_xyz_123")
	_, err := UnwrapEnvelope[prepDTO](cb, "order.prepare", RawHTTPResponse{
		StatusCode: 200,
		Headers:    riskHdr,
		Body:       []byte(`{"code":0,"data":{}}`),
	})
	if !errx.IsCode(err, errx.CodeChallengeRequired) {
		t.Fatalf("expected CodeChallengeRequired from risk header, got %v", err)
	}
	if e, ok := errx.As(err); !ok || e.Meta["gaia_vvoucher"] != "voucher_xyz_123" {
		t.Fatalf("expected captured gaia_vvoucher metadata, got %+v", e)
	}

	_, err = UnwrapEnvelope[prepDTO](cb, "order.prepare", RawHTTPResponse{
		StatusCode: 200,
		Body:       []byte(`{"errno":100009,"msg":"手慢了，票已售罄"}`),
	})
	if !errx.IsCode(err, errx.CodeStockOut) {
		t.Fatalf("expected CodeStockOut, got %v", err)
	}

	for i := 0; i < 3; i++ {
		_, unknownErr := UnwrapEnvelope[prepDTO](cb, "order.prepare", RawHTTPResponse{
			StatusCode: 200,
			Body:       []byte(`{"code":999888,"message":"brand new upstream rule"}`),
		})
		if !errx.IsCode(unknownErr, errx.CodePlatformRejected) {
			t.Fatalf("expected fallback CodePlatformRejected, got %v", unknownErr)
		}
	}

	anomalies := drift.Snapshot()
	foundUnknown := false
	for _, a := range anomalies {
		if a.Kind == DriftUnknownBusinessCode && a.RawValue == "999888" && a.Count == 3 {
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatalf("expected deduplicated drift count=3 for 999888, got %+v", anomalies)
	}

	sent := time.Date(2026, 9, 30, 12, 31, 42, 0, time.UTC)
	recv := sent.Add(40 * time.Millisecond)
	dateHdr := make(http.Header)
	dateHdr.Set("Date", "Wed, 30 Sep 2026 12:31:43 GMT")
	sample, ok := ExtractServerClockSample(RawHTTPResponse{
		StatusCode: 200,
		Headers:    dateHdr,
		SentAt:     sent,
		ReceivedAt: recv,
	})
	if !ok || sample.RTT != 40*time.Millisecond {
		t.Fatalf("ExtractServerClockSample failed: %+v ok=%v", sample, ok)
	}
}
