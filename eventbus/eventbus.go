// Package eventbus provides generic, typed, non-blocking pub/sub topics with
// explicit backpressure policies so high-frequency worker/stock events never
// stall critical execution goroutines when UI or telemetry consumers lag.
package eventbus

import (
	"context"
	"sync"

	"github.com/zakotixera/tix-shared/errx"
)

// OverflowPolicy controls how a channel subscriber handles buffer saturation.
type OverflowPolicy int

const (
	// OverflowDropOldest evicts the oldest unread event and enqueues the latest event.
	// Ideal for UI snapshots, countdowns, and real-time stock views.
	OverflowDropOldest OverflowPolicy = iota
	// OverflowDropNewest discards the incoming event if the subscriber buffer is full.
	OverflowDropNewest
)

// Topic is a strongly typed pub/sub channel multiplexor for events of type T.
type Topic[T any] struct {
	mu       sync.RWMutex
	closed   bool
	nextID   uint64
	subs     map[uint64]*subChan[T]
	handlers map[uint64]func(T)
}

type subChan[T any] struct {
	mu     sync.Mutex
	closed bool
	ch     chan T
	policy OverflowPolicy
}

// NewTopic creates a typed pub/sub Topic[T].
func NewTopic[T any]() *Topic[T] {
	return &Topic[T]{
		subs:     make(map[uint64]*subChan[T]),
		handlers: make(map[uint64]func(T)),
	}
}

// Publish broadcasts event to all active channel subscribers and synchronous handlers.
func (t *Topic[T]) Publish(event T) error {
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return errx.New(errx.CodeUnavailable, "eventbus: topic closed")
	}
	chSubs := make([]*subChan[T], 0, len(t.subs))
	for _, s := range t.subs {
		chSubs = append(chSubs, s)
	}
	fns := make([]func(T), 0, len(t.handlers))
	for _, fn := range t.handlers {
		fns = append(fns, fn)
	}
	t.mu.RUnlock()

	for _, s := range chSubs {
		s.deliver(event)
	}
	for _, fn := range fns {
		fn(event)
	}
	return nil
}

// Subscribe creates a buffered channel subscription bound to ctx and returns
// the receive channel plus an explicit unsubscribe function.
func (t *Topic[T]) Subscribe(ctx context.Context, bufferSize int, policy OverflowPolicy) (stream <-chan T, unsubscribe func()) {
	if bufferSize <= 0 {
		bufferSize = 16
	}
	sc := &subChan[T]{
		ch:     make(chan T, bufferSize),
		policy: policy,
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		close(sc.ch)
		return sc.ch, func() {}
	}
	t.nextID++
	id := t.nextID
	t.subs[id] = sc
	t.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			t.mu.Lock()
			delete(t.subs, id)
			t.mu.Unlock()
			sc.close()
		})
	}

	if ctx != nil {
		go func() {
			<-ctx.Done()
			unsub()
		}()
	}
	return sc.ch, unsub
}

// On registers a synchronous inline callback for events on Topic[T].
func (t *Topic[T]) On(fn func(T)) func() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return func() {}
	}
	t.nextID++
	id := t.nextID
	t.handlers[id] = fn
	t.mu.Unlock()

	return func() {
		t.mu.Lock()
		delete(t.handlers, id)
		t.mu.Unlock()
	}
}

// Close closes the topic and all active subscriber channels.
func (t *Topic[T]) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	subs := make([]*subChan[T], 0, len(t.subs))
	for id, s := range t.subs {
		subs = append(subs, s)
		delete(t.subs, id)
	}
	clear(t.handlers)
	t.mu.Unlock()

	for _, s := range subs {
		s.close()
	}
}

func (s *subChan[T]) deliver(ev T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- ev:
		return
	default:
	}
	if s.policy == OverflowDropOldest {
		select {
		case <-s.ch:
		default:
		}
		select {
		case s.ch <- ev:
		default:
		}
	}
}

func (s *subChan[T]) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
}
