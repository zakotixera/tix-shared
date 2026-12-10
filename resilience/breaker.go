package resilience

import (
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// BreakerState represents the active state of a circuit breaker.
type BreakerState string

const (
	StateClosed   BreakerState = "closed"
	StateOpen     BreakerState = "open"
	StateHalfOpen BreakerState = "half_open"
)

// BreakerOptions configures a three-state circuit breaker.
type BreakerOptions struct {
	MinRequests  int
	FailureRatio float64
	OpenTimeout  time.Duration
	HalfOpenMax  int
	Clock        clock.Clock
	CountAsFault func(err error) bool
}

// Breaker protects upstream platform endpoints or peer nodes from cascading overload.
type Breaker struct {
	opts BreakerOptions

	mu               sync.Mutex
	state            BreakerState
	openedAt         time.Time
	total            int
	failures         int
	halfOpenInFlight int
	halfOpenSuccess  int
}

// NewBreaker constructs a Breaker with sensible defaults where omitted.
func NewBreaker(opts BreakerOptions) *Breaker {
	if opts.MinRequests <= 0 {
		opts.MinRequests = 5
	}
	if opts.FailureRatio <= 0 || opts.FailureRatio > 1 {
		opts.FailureRatio = 0.5
	}
	if opts.OpenTimeout <= 0 {
		opts.OpenTimeout = 10 * time.Second
	}
	if opts.HalfOpenMax <= 0 {
		opts.HalfOpenMax = 2
	}
	if opts.Clock == nil {
		opts.Clock = clock.Real()
	}
	if opts.CountAsFault == nil {
		opts.CountAsFault = func(err error) bool {
			// Domain rejections (e.g. StockOut, InvalidArgument) are NOT transport/system faults.
			switch errx.CodeOf(err) {
			case errx.CodeTimeout, errx.CodeUnavailable, errx.CodePlatformMaintenance, errx.CodeProxyBlocked, errx.CodeInternal:
				return true
			default:
				return false
			}
		}
	}
	return &Breaker{
		opts:  opts,
		state: StateClosed,
	}
}

// State returns the current BreakerState (evaluating Open -> HalfOpen timeout transitions).
func (b *Breaker) State() BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceStateLocked()
	return b.state
}

// Execute runs fn if the circuit permits traffic, updating breaker counters on completion.
func (b *Breaker) Execute(fn func() error) error {
	if err := b.beforeRequest(); err != nil {
		return err
	}
	err := fn()
	b.afterRequest(err)
	return err
}

func (b *Breaker) beforeRequest() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceStateLocked()

	switch b.state {
	case StateOpen:
		return errx.New(errx.CodeUnavailable, "circuit breaker is open")
	case StateHalfOpen:
		if b.halfOpenInFlight >= b.opts.HalfOpenMax {
			return errx.New(errx.CodeUnavailable, "circuit breaker half-open probe limit reached")
		}
		b.halfOpenInFlight++
		return nil
	default:
		return nil
	}
}

func (b *Breaker) afterRequest(err error) {
	fault := err != nil && b.opts.CountAsFault(err)

	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateClosed:
		b.total++
		if fault {
			b.failures++
		}
		if b.total >= b.opts.MinRequests && float64(b.failures)/float64(b.total) >= b.opts.FailureRatio {
			b.tripLocked()
		}
	case StateHalfOpen:
		if b.halfOpenInFlight > 0 {
			b.halfOpenInFlight--
		}
		if fault {
			b.tripLocked()
			return
		}
		b.halfOpenSuccess++
		if b.halfOpenSuccess >= b.opts.HalfOpenMax {
			b.resetLocked()
		}
	}
}

func (b *Breaker) advanceStateLocked() {
	if b.state == StateOpen && b.opts.Clock.Since(b.openedAt) >= b.opts.OpenTimeout {
		b.state = StateHalfOpen
		b.halfOpenInFlight = 0
		b.halfOpenSuccess = 0
	}
}

func (b *Breaker) tripLocked() {
	b.state = StateOpen
	b.openedAt = b.opts.Clock.Now()
	b.total = 0
	b.failures = 0
	b.halfOpenInFlight = 0
	b.halfOpenSuccess = 0
}

func (b *Breaker) resetLocked() {
	b.state = StateClosed
	b.total = 0
	b.failures = 0
	b.halfOpenInFlight = 0
	b.halfOpenSuccess = 0
}
