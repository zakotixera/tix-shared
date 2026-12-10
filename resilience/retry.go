// Package resilience provides fault-tolerance primitives for high-concurrency
// platform adapters and distributed node RPCs: jittered retry, circuit breaker,
// token-bucket rate limiters, and generic singleflight request coalescing.
package resilience

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// RetryPolicy configures bounded retry with exponential backoff and full jitter.
type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
	Jitter      bool
	ShouldRetry func(err error) bool
}

// DefaultRetryPolicy returns a balanced default retry policy for transient network calls.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   80 * time.Millisecond,
		MaxDelay:    2 * time.Second,
		Jitter:      true,
		ShouldRetry: func(err error) bool {
			// Only automatically loop on immediate/backoff classes; reauth/challenge/proxy
			// switches are handled at a higher orchestration layer unless overridden.
			rc := errx.RetryClassOf(err)
			return rc == errx.RetryImmediate || rc == errx.RetryBackoff
		},
	}
}

// Retry executes fn up to p.MaxAttempts times using clk for context-aware waits.
func Retry[T any](ctx context.Context, clk clock.Clock, p RetryPolicy, fn func(ctx context.Context, attempt int) (T, error)) (T, error) {
	var zero T
	if clk == nil {
		clk = clock.Real()
	}
	maxAttempts := p.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	should := p.ShouldRetry
	if should == nil {
		should = DefaultRetryPolicy().ShouldRetry
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, errx.FromContext(err)
		}
		val, err := fn(ctx, attempt)
		if err == nil {
			return val, nil
		}
		lastErr = err
		if attempt == maxAttempts || !should(err) {
			return zero, lastErr
		}

		delay := computeDelay(p, attempt, err)
		if delay > 0 {
			if sleepErr := clk.Sleep(ctx, delay); sleepErr != nil {
				return zero, errx.FromContext(sleepErr)
			}
		}
	}
	return zero, lastErr
}

func computeDelay(p RetryPolicy, attempt int, err error) time.Duration {
	if e, ok := errx.As(err); ok && e.RetryAfter > 0 {
		if p.MaxDelay > 0 && e.RetryAfter > p.MaxDelay {
			return p.MaxDelay
		}
		return e.RetryAfter
	}
	if errx.RetryClassOf(err) == errx.RetryImmediate {
		return 0
	}
	base := p.BaseDelay
	if base <= 0 {
		base = 50 * time.Millisecond
	}
	maxD := p.MaxDelay
	if maxD <= 0 {
		maxD = 2 * time.Second
	}

	shift := attempt - 1
	if shift > 20 {
		shift = 20
	}
	delay := base * time.Duration(1<<shift)
	if delay > maxD || delay <= 0 {
		delay = maxD
	}
	if p.Jitter && delay > 1 {
		// Equal jitter: [delay/2, delay) to guarantee progress while desynchronizing bursts.
		half := int64(delay / 2)
		delay = time.Duration(half + rand.Int64N(half+1))
	}
	return delay
}
