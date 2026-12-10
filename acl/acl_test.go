package acl

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/httpx"
	"github.com/zakotixera/tix-shared/money"
)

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
		Extra     FlexObject[extraDetail]   `json:"extra"`      // PHP returns [] when empty!
		Tags      FlexSlice[string]         `json:"tags"`       // Upstream returns single string instead of array!
		Buyers    EmbeddedJSON[[]buyerItem] `json:"buyer_info"` // Double-encoded JSON string!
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
	// 2026-10-01 20:00:00 UTC+8 == 2026-10-01 12:00:00 UTC.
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

	// 1. Risk voucher header intercepts immediately as CodeChallengeRequired.
	riskHdr := make(http.Header)
	riskHdr.Set("X-Bili-Gaia-Vvoucher", "voucher_xyz_123")
	_, err := UnwrapEnvelope[prepDTO](cb, "order.prepare", &httpx.Response{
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

	// 2. Known business code 100009 maps to CodeStockOut.
	_, err = UnwrapEnvelope[prepDTO](cb, "order.prepare", &httpx.Response{
		StatusCode: 200,
		Body:       []byte(`{"errno":100009,"msg":"手慢了，票已售罄"}`),
	})
	if !errx.IsCode(err, errx.CodeStockOut) {
		t.Fatalf("expected CodeStockOut, got %v", err)
	}

	// 3. Brand-new unknown business code 999888 records a DriftAnomaly once even if repeated!
	for i := 0; i < 3; i++ {
		_, err = UnwrapEnvelope[prepDTO](cb, "order.prepare", &httpx.Response{
			StatusCode: 200,
			Body:       []byte(`{"code":999888,"message":"brand new upstream rule"}`),
		})
		if !errx.IsCode(err, errx.CodePlatformRejected) {
			t.Fatalf("expected fallback CodePlatformRejected, got %v", err)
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

	// 4. Server clock extraction from HTTP Date header.
	sent := time.Date(2026, 9, 30, 12, 31, 42, 0, time.UTC)
	recv := sent.Add(40 * time.Millisecond)
	dateHdr := make(http.Header)
	dateHdr.Set("Date", "Wed, 30 Sep 2026 12:31:43 GMT")
	sample, ok := ExtractServerClockSample(&httpx.Response{
		StatusCode: 200,
		Headers:    dateHdr,
		SentAt:     sent,
		ReceivedAt: recv,
	})
	if !ok || sample.RTT != 40*time.Millisecond {
		t.Fatalf("ExtractServerClockSample failed: %+v ok=%v", sample, ok)
	}
}
