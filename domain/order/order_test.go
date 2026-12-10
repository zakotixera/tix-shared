package order

import (
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
)

func TestPrepareTokenValidationAndPriceCeiling(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	pt := PrepareToken{
		Token:        "prep_tok_999",
		Platform:     "bilishow",
		AccountID:    id.MustNew(id.PrefixAccount),
		TotalPayable: money.MustNew(96000, money.CNY),
		IssuedAt:     now,
		ExpiresAt:    now.Add(2 * time.Minute),
	}

	okCap := money.MustNew(100000, money.CNY)
	if err := pt.ValidateUsable(now.Add(10*time.Second), &okCap); err != nil {
		t.Fatalf("expected valid prepare token, got %v", err)
	}

	lowCap := money.MustNew(80000, money.CNY)
	if err := pt.ValidateUsable(now.Add(10*time.Second), &lowCap); !errx.IsCode(err, errx.CodePriceChanged) {
		t.Fatalf("expected CodePriceChanged when exceeding ceiling, got %v", err)
	}

	if err := pt.ValidateUsable(now.Add(3*time.Minute), nil); !errx.IsCode(err, errx.CodeTimeout) {
		t.Fatalf("expected CodeTimeout when expired, got %v", err)
	}
}
