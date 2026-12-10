package resilience

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// Limiter implements a thread-safe token-bucket rate limiter without third-party dependencies.
type Limiter struct {
	clk   clock.Clock
	rate  float64 // tokens per second
	burst float64

	mu     sync.Mutex
	tokens float64
	last   time.Time
}

// NewLimiter constructs a token-bucket Limiter emitting ratePerSec tokens with max burst capacity.
func NewLimiter(ratePerSec float64, burst int, clk clock.Clock) *Limiter {
	if clk == nil {
		clk = clock.Real()
	}
	if ratePerSec <= 0 {
		ratePerSec = 1
	}
	if burst <= 0 {
		burst = 1
	}
	return &Limiter{
		clk:    clk,
		rate:   ratePerSec,
		burst:  float64(burst),
		tokens: float64(burst),
		last:   clk.Now(),
	}
}

// Allow consumes 1 token immediately if available, returning false without
// borrowing future tokens when throttled.
func (l *Limiter) Allow() bool {
	return l.reserve(l.clk.Now(), false) == 0
}

// Wait blocks until 1 token is acquired or ctx is canceled/expired.
func (l *Limiter) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errx.FromContext(err)
	}
	delay := l.reserve(l.clk.Now(), true)
	if delay <= 0 {
		return nil
	}
	if deadline, ok := ctx.Deadline(); ok && l.clk.Now().Add(delay).After(deadline) {
		return errx.New(errx.CodeRateLimited, "rate limiter wait exceeds context deadline")
	}
	if err := l.clk.Sleep(ctx, delay); err != nil {
		return errx.FromContext(err)
	}
	return nil
}

func (l *Limiter) reserve(now time.Time, borrowFuture bool) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = math.Min(l.burst, l.tokens+elapsed*l.rate)
		l.last = now
	}
	if l.tokens >= 1 {
		l.tokens--
		return 0
	}
	deficit := 1 - l.tokens
	if borrowFuture {
		l.tokens--
	}
	waitSec := deficit / l.rate
	return time.Duration(waitSec * float64(time.Second))
}

// KeyedLimiter manages per-key token-bucket limiters (e.g. per account ID or proxy endpoint).
type KeyedLimiter struct {
	rate  float64
	burst int
	clk   clock.Clock

	mu      sync.RWMutex
	buckets map[string]*Limiter
}

// NewKeyedLimiter creates a per-key limiter pool with shared rate and burst parameters.
func NewKeyedLimiter(ratePerSec float64, burst int, clk clock.Clock) *KeyedLimiter {
	if clk == nil {
		clk = clock.Real()
	}
	return &KeyedLimiter{
		rate:    ratePerSec,
		burst:   burst,
		clk:     clk,
		buckets: make(map[string]*Limiter),
	}
}

// For returns the Limiter dedicated to key, creating it lazily if absent.
func (kl *KeyedLimiter) For(key string) *Limiter {
	kl.mu.RLock()
	lim, ok := kl.buckets[key]
	kl.mu.RUnlock()
	if ok {
		return lim
	}
	kl.mu.Lock()
	defer kl.mu.Unlock()
	if lim, ok = kl.buckets[key]; ok {
		return lim
	}
	lim = NewLimiter(kl.rate, kl.burst, kl.clk)
	kl.buckets[key] = lim
	return lim
}
