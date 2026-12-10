// Package clock provides deterministic time abstractions and RTT-filtered
// remote server clock synchronization for millisecond-coordinated distributed
// task releases.
package clock

import (
	"context"
	"sync"
	"time"
)

// Clock abstracts wall-clock reads and context-aware waits.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	Until(t time.Time) time.Duration
	Sleep(ctx context.Context, d time.Duration) error
}

// Real returns a Clock backed by the host OS clock.
func Real() Clock { return realClock{} }

type realClock struct{}

func (realClock) Now() time.Time                  { return time.Now() }
func (realClock) Since(t time.Time) time.Duration { return time.Since(t) }
func (realClock) Until(t time.Time) time.Duration { return time.Until(t) }

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// FakeClock is a thread-safe, manually controlled Clock for deterministic tests.
type FakeClock struct {
	mu      sync.Mutex
	cur     time.Time
	waiters []*fakeWaiter
}

type fakeWaiter struct {
	deadline time.Time
	ch       chan struct{}
}

// NewFake creates a FakeClock initialized to initial.
func NewFake(initial time.Time) *FakeClock {
	return &FakeClock{cur: initial}
}

func (f *FakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

func (f *FakeClock) Since(t time.Time) time.Duration {
	return f.Now().Sub(t)
}

func (f *FakeClock) Until(t time.Time) time.Duration {
	return t.Sub(f.Now())
}

// Advance moves the fake clock forward by d and wakes all sleepers whose deadlines have passed.
func (f *FakeClock) Advance(d time.Duration) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cur = f.cur.Add(d)
	remaining := f.waiters[:0]
	for _, w := range f.waiters {
		if !f.cur.Before(w.deadline) {
			close(w.ch)
		} else {
			remaining = append(remaining, w)
		}
	}
	f.waiters = remaining
	return f.cur
}

func (f *FakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	f.mu.Lock()
	w := &fakeWaiter{
		deadline: f.cur.Add(d),
		ch:       make(chan struct{}),
	}
	f.waiters = append(f.waiters, w)
	f.mu.Unlock()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.ch:
		return nil
	}
}
