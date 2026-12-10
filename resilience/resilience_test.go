package resilience

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

func TestRetryRespectsRetryAfterAndRecovers(t *testing.T) {
	fc := clock.NewFake(time.Unix(1700000000, 0))
	var attempts atomic.Int32

	type result struct {
		val string
		err error
	}
	ch := make(chan result, 1)

	go func() {
		v, err := Retry(context.Background(), fc, RetryPolicy{
			MaxAttempts: 3,
			BaseDelay:   100 * time.Millisecond,
			MaxDelay:    time.Second,
			Jitter:      false,
		}, func(_ context.Context, attempt int) (string, error) {
			attempts.Add(1)
			if attempt < 3 {
				return "", errx.New(errx.CodeRateLimited, "slow down").WithRetryAfter(200 * time.Millisecond)
			}
			return "ok", nil
		})
		ch <- result{v, err}
	}()

	time.Sleep(10 * time.Millisecond)
	fc.Advance(200 * time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	fc.Advance(200 * time.Millisecond)

	res := <-ch
	if res.err != nil || res.val != "ok" || attempts.Load() != 3 {
		t.Fatalf("unexpected retry outcome: res=%+v attempts=%d", res, attempts.Load())
	}
}

func TestBreakerStateLifecycle(t *testing.T) {
	fc := clock.NewFake(time.Unix(1700000000, 0))
	cb := NewBreaker(BreakerOptions{
		MinRequests:  4,
		FailureRatio: 0.5,
		OpenTimeout:  5 * time.Second,
		HalfOpenMax:  2,
		Clock:        fc,
	})

	// Domain error StockOut should NOT trip the circuit breaker.
	for i := 0; i < 6; i++ {
		_ = cb.Execute(func() error { return errx.New(errx.CodeStockOut, "sold out") })
	}
	if cb.State() != StateClosed {
		t.Fatalf("StockOut should not trip breaker, got %s", cb.State())
	}

	// System timeouts SHOULD trip the circuit breaker.
	cb2 := NewBreaker(BreakerOptions{
		MinRequests:  2,
		FailureRatio: 0.5,
		OpenTimeout:  5 * time.Second,
		HalfOpenMax:  1,
		Clock:        fc,
	})
	_ = cb2.Execute(func() error { return errx.New(errx.CodeTimeout, "timeout 1") })
	_ = cb2.Execute(func() error { return errx.New(errx.CodeTimeout, "timeout 2") })

	if cb2.State() != StateOpen {
		t.Fatalf("expected StateOpen, got %s", cb2.State())
	}
	if err := cb2.Execute(func() error { return nil }); !errx.IsCode(err, errx.CodeUnavailable) {
		t.Fatalf("expected fast-fail unavailable while open, got %v", err)
	}

	// Advance past OpenTimeout -> HalfOpen -> 1 success -> Closed.
	fc.Advance(6 * time.Second)
	if cb2.State() != StateHalfOpen {
		t.Fatalf("expected StateHalfOpen, got %s", cb2.State())
	}
	if err := cb2.Execute(func() error { return nil }); err != nil {
		t.Fatalf("half-open probe failed: %v", err)
	}
	if cb2.State() != StateClosed {
		t.Fatalf("expected recovery to StateClosed, got %s", cb2.State())
	}
}

func TestLimiterAndSingleflight(t *testing.T) {
	fc := clock.NewFake(time.Unix(1700000000, 0))
	kl := NewKeyedLimiter(10, 2, fc) // 10 req/s, burst 2

	lim := kl.For("acc_01")
	for i := 0; i < 2; i++ {
		if !lim.Allow() {
			t.Fatalf("expected initial burst token %d to pass", i+1)
		}
	}
	if lim.Allow() {
		t.Fatalf("expected 3rd immediate call to be throttled")
	}
	fc.Advance(100 * time.Millisecond) // +1 token
	if !lim.Allow() {
		t.Fatalf("expected refilled token after 100ms")
	}

	var sf Singleflight[string, int]
	var calls atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, err := sf.Do(context.Background(), "sku_42", func() (int, error) {
				calls.Add(1)
				time.Sleep(25 * time.Millisecond)
				return 99, nil
			})
			if err != nil || v != 99 {
				t.Errorf("unexpected sf result: v=%d err=%v", v, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected singleflight to coalesce 8 callers into 1 call, got %d", calls.Load())
	}
}
