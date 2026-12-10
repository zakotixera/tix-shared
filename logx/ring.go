package logx

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

// Entry is a JSON-serializable structured log record suitable for live streaming
// over node telemetry frames or binding directly into MyGo frontend log views.
type Entry struct {
	Seq     uint64            `json:"seq"`
	Time    time.Time         `json:"time"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	TaskID  id.ID             `json:"task_id,omitempty"`
	NodeID  id.ID             `json:"node_id,omitempty"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// RingBuffer retains the most recent N redacted structured log entries in memory
// and optionally pushes entries to live subscribers.
type RingBuffer struct {
	mu       sync.RWMutex
	cap      int
	buf      []Entry
	head     int
	count    int
	seq      uint64
	nextSub  uint64
	watchers map[uint64]func(Entry)
}

// NewRingBuffer creates a bounded RingBuffer of capacity (defaults to 512 if <= 0).
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = 512
	}
	return &RingBuffer{
		cap:      capacity,
		buf:      make([]Entry, capacity),
		watchers: make(map[uint64]func(Entry)),
	}
}

// Append stores entry in the ring and notifies registered watchers outside the lock.
func (rb *RingBuffer) Append(entry Entry) Entry {
	rb.mu.Lock()
	rb.seq++
	entry.Seq = rb.seq
	rb.buf[rb.head] = entry
	rb.head = (rb.head + 1) % rb.cap
	if rb.count < rb.cap {
		rb.count++
	}
	cbs := make([]func(Entry), 0, len(rb.watchers))
	for _, fn := range rb.watchers {
		cbs = append(cbs, fn)
	}
	rb.mu.Unlock()

	for _, fn := range cbs {
		fn(entry)
	}
	return entry
}

// Snapshot returns entries in chronological order, optionally filtered by taskID
// and/or minimum sequence number (afterSeq).
func (rb *RingBuffer) Snapshot(taskID id.ID, afterSeq uint64) []Entry {
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	out := make([]Entry, 0, rb.count)
	start := (rb.head - rb.count + rb.cap) % rb.cap
	for i := 0; i < rb.count; i++ {
		e := rb.buf[(start+i)%rb.cap]
		if e.Seq <= afterSeq {
			continue
		}
		if !taskID.IsZero() && e.TaskID != taskID {
			continue
		}
		cp := e
		if len(e.Attrs) > 0 {
			cp.Attrs = maps.Clone(e.Attrs)
		}
		out = append(out, cp)
	}
	return out
}

// Subscribe registers fn to receive new log entries and returns an unsubscribe closure.
func (rb *RingBuffer) Subscribe(fn func(Entry)) func() {
	rb.mu.Lock()
	rb.nextSub++
	subID := rb.nextSub
	rb.watchers[subID] = fn
	rb.mu.Unlock()

	return func() {
		rb.mu.Lock()
		delete(rb.watchers, subID)
		rb.mu.Unlock()
	}
}

type teeHandler struct {
	primary slog.Handler
	ring    *RingBuffer
	pre     []slog.Attr
}

func (t *teeHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return t.primary.Enabled(ctx, l)
}

func (t *teeHandler) Handle(ctx context.Context, r slog.Record) error {
	attrs := make(map[string]string, r.NumAttrs()+len(t.pre))
	var taskID, nodeID id.ID

	collect := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Key == "" {
			return
		}
		val := a.Value.String()
		if IsSensitiveKey(a.Key) {
			val = secret.RedactedPlaceholder
		}
		switch a.Key {
		case "task_id":
			taskID = id.ID(val)
		case "node_id":
			nodeID = id.ID(val)
		default:
			attrs[a.Key] = val
		}
	}

	for _, a := range t.pre {
		collect(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		collect(a)
		return true
	})

	t.ring.Append(Entry{
		Time:    r.Time,
		Level:   r.Level.String(),
		Message: r.Message,
		TaskID:  taskID,
		NodeID:  nodeID,
		Attrs:   attrs,
	})
	return t.primary.Handle(ctx, r)
}

func (t *teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(t.pre)+len(attrs))
	merged = append(merged, t.pre...)
	merged = append(merged, attrs...)
	return &teeHandler{
		primary: t.primary.WithAttrs(attrs),
		ring:    t.ring,
		pre:     merged,
	}
}

func (t *teeHandler) WithGroup(name string) slog.Handler {
	return &teeHandler{
		primary: t.primary.WithGroup(name),
		ring:    t.ring,
		pre:     t.pre,
	}
}
