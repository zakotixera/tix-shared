// Package client provides CGO-free state management, view models, typed IPC
// bind facades, and interactive challenge/payment handoff primitives tailored
// for the cross-platform MyGo frontend client (both Native Go UI frame loops
// and WebFrontend mygo.Bind() TypeScript IPC bridges).
package client

import (
	"sync"
	"sync/atomic"
)

// StateStore holds an immutable snapshot of type S via atomic.Pointer so Native Go
// UI render frames (60/120 FPS) read state with zero mutex contention, while
// copy-on-write Updates notify dirty-frame / WebView push subscribers cleanly.
type StateStore[S any] struct {
	ptr       atomic.Pointer[S]
	cloneFn   func(S) S
	mu        sync.Mutex
	nextID    uint64
	listeners map[uint64]func(S)
}

// NewStateStore creates a reactive StateStore initialized with initial.
// Optional cloneFn performs deep copies of slice/map fields inside S prior to mutation.
func NewStateStore[S any](initial S, cloneFn func(S) S) *StateStore[S] {
	s := &StateStore[S]{
		cloneFn:   cloneFn,
		listeners: make(map[uint64]func(S)),
	}
	cp := initial
	if cloneFn != nil {
		cp = cloneFn(initial)
	}
	s.ptr.Store(&cp)
	return s
}

// Ptr returns a read-only pointer to the current immutable snapshot without locking.
// Callers MUST treat the pointed value as strictly read-only.
func (s *StateStore[S]) Ptr() *S {
	return s.ptr.Load()
}

// Snapshot returns a value copy of the current immutable state without locking.
func (s *StateStore[S]) Snapshot() S {
	v := *s.ptr.Load()
	if s.cloneFn != nil {
		return s.cloneFn(v)
	}
	return v
}

// Update clones the latest state, runs mutate(&draft), publishes the new snapshot
// atomically, and notifies all registered UI/IPC listeners outside the write lock.
func (s *StateStore[S]) Update(mutate func(draft *S)) S {
	s.mu.Lock()
	cur := *s.ptr.Load()
	draft := cur
	if s.cloneFn != nil {
		draft = s.cloneFn(cur)
	}
	mutate(&draft)
	published := draft
	s.ptr.Store(&published)

	cbs := make([]func(S), 0, len(s.listeners))
	for _, fn := range s.listeners {
		cbs = append(cbs, fn)
	}
	s.mu.Unlock()

	for _, fn := range cbs {
		fn(published)
	}
	return published
}

// Subscribe registers fn to fire after every state Update (e.g. triggering MyGo
// window invalidation or pushing WebView IPC events) and returns an unsubscribe closure.
func (s *StateStore[S]) Subscribe(fn func(S)) func() {
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	s.listeners[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}
