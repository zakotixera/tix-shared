package idempotency

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

func TestExecuteReplayMismatchAndErrorRelease(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC))
	store := NewMemoryStore(fc)

	key := DeriveOrderKey(
		id.MustNew(id.PrefixTenant),
		id.MustNew(id.PrefixTask),
		id.MustNew(id.PrefixAccount),
		"sku_vip",
		2,
	)
	fp1, _ := Fingerprint(map[string]any{"sku": "sku_vip", "qty": 2})
	fp2, _ := Fingerprint(map[string]any{"sku": "sku_vip", "qty": 3})

	var executions atomic.Int32

	// 1. Transient failure must release the reservation so the next retry can proceed!
	_, _, err := Execute(context.Background(), store, key, fp1, time.Minute, func(_ context.Context) (string, error) {
		executions.Add(1)
		return "", errx.New(errx.CodeUnavailable, "upstream timeout")
	})
	if err == nil {
		t.Fatalf("expected transient error")
	}

	// 2. Retry succeeds and caches order number.
	ordNo, replayed, err := Execute(context.Background(), store, key, fp1, 10*time.Minute, func(_ context.Context) (string, error) {
		executions.Add(1)
		return "ORD_2026_001", nil
	})
	if err != nil || replayed || ordNo != "ORD_2026_001" {
		t.Fatalf("unexpected first success: ord=%s replayed=%v err=%v", ordNo, replayed, err)
	}

	// 3. Duplicate submission with same key + fingerprint replays cached result WITHOUT invoking fn!
	ordNo2, replayed2, err := Execute(context.Background(), store, key, fp1, 10*time.Minute, func(_ context.Context) (string, error) {
		executions.Add(1)
		return "ORD_DUPLICATE_BAD", nil
	})
	if err != nil || !replayed2 || ordNo2 != "ORD_2026_001" || executions.Load() != 2 {
		t.Fatalf("expected cached replay without 3rd execution: ord=%s replayed=%v execs=%d err=%v",
			ordNo2, replayed2, executions.Load(), err)
	}

	// 4. Reusing key with mutated payload fingerprint must fail with CodeConflict!
	if _, _, err := Execute(context.Background(), store, key, fp2, 10*time.Minute, func(_ context.Context) (string, error) {
		return "BAD", nil
	}); !errx.IsCode(err, errx.CodeConflict) {
		t.Fatalf("expected CodeConflict on fingerprint mismatch, got %v", err)
	}
}
