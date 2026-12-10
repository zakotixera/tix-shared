package resilience

import (
	"context"
	"sync"
)

// Singleflight coalesces concurrent in-flight calls sharing key K so thundering
// herds of tasks probing the same product catalog or server clock share one upstream call.
type Singleflight[K comparable, V any] struct {
	mu    sync.Mutex
	calls map[K]*sfCall[V]
}

type sfCall[V any] struct {
	done chan struct{}
	val  V
	err  error
}

// Do executes fn once for all concurrent callers presenting key while fn is in flight.
// Unlike basic singleflight, individual waiting callers still respect their own ctx cancellation.
func (g *Singleflight[K, V]) Do(ctx context.Context, key K, fn func() (V, error)) (v V, shared bool, err error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[K]*sfCall[V])
	}
	if existing, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			var zero V
			return zero, true, ctx.Err()
		case <-existing.done:
			return existing.val, true, existing.err
		}
	}
	c := &sfCall[V]{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	c.val, c.err = fn()
	return c.val, false, c.err
}
