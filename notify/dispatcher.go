package notify

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// RouteRule binds message Categories and minimum Priority thresholds to named Senders.
type RouteRule struct {
	Name        string     `json:"name"`
	Categories  []Category `json:"categories,omitempty"` // Empty matches all categories.
	MinPriority Priority   `json:"min_priority,omitempty"`
	Senders     []string   `json:"senders"`
}

func (r RouteRule) matches(msg Message) bool {
	if r.MinPriority != "" && !msg.Priority.AtLeast(r.MinPriority) {
		return false
	}
	if len(r.Categories) > 0 && !slices.Contains(r.Categories, msg.Category) {
		return false
	}
	return true
}

// DispatcherOptions configures multi-channel routing, storm deduplication, and timeouts.
type DispatcherOptions struct {
	Clock          clock.Clock
	DedupeWindow   time.Duration // Suppresses identical (TenantID + DedupeKey) alerts within window.
	ChannelTimeout time.Duration
}

// Dispatcher fans out Messages across matched Senders concurrently with storm
// suppression and structured per-channel Receipt reporting.
type Dispatcher struct {
	clk            clock.Clock
	dedupeWindow   time.Duration
	channelTimeout time.Duration

	mu      sync.RWMutex
	senders map[string]Sender
	rules   []RouteRule

	dedupeMu sync.Mutex
	seen     map[string]time.Time
}

// NewDispatcher constructs a notification Dispatcher.
func NewDispatcher(opts DispatcherOptions) *Dispatcher {
	clk := opts.Clock
	if clk == nil {
		clk = clock.Real()
	}
	win := opts.DedupeWindow
	if win <= 0 {
		win = 60 * time.Second
	}
	to := opts.ChannelTimeout
	if to <= 0 {
		to = 5 * time.Second
	}
	return &Dispatcher{
		clk:            clk,
		dedupeWindow:   win,
		channelTimeout: to,
		senders:        make(map[string]Sender),
		seen:           make(map[string]time.Time),
	}
}

// RegisterSender adds or replaces a named Sender.
func (d *Dispatcher) RegisterSender(s Sender) error {
	if s == nil || s.Name() == "" {
		return errx.New(errx.CodeInvalidArgument, "notify: nil or unnamed Sender")
	}
	d.mu.Lock()
	d.senders[s.Name()] = s
	d.mu.Unlock()
	return nil
}

// SetRules atomically replaces the routing table.
func (d *Dispatcher) SetRules(rules []RouteRule) {
	d.mu.Lock()
	d.rules = slices.Clone(rules)
	d.mu.Unlock()
}

// Dispatch validates msg, enforces storm deduplication, resolves unique target
// Senders across all matching RouteRules, and delivers concurrently.
// If deduplicated, suppressed is true and receipts is empty.
func (d *Dispatcher) Dispatch(ctx context.Context, msg Message) (receipts []Receipt, suppressed bool, err error) {
	if msg.Priority == "" {
		msg.Priority = PriorityNormal
	}
	if err := msg.Validate(); err != nil {
		return nil, false, err
	}

	if msg.DedupeKey != "" && d.shouldSuppress(msg) {
		return nil, true, nil
	}

	targets := d.resolveSenders(msg)
	if len(targets) == 0 {
		return nil, false, nil
	}

	receipts = make([]Receipt, len(targets))
	var wg sync.WaitGroup
	for i, sender := range targets {
		wg.Add(1)
		go func(idx int, s Sender) {
			defer wg.Done()
			sendCtx, cancel := context.WithTimeout(ctx, d.channelTimeout)
			defer cancel()

			start := d.clk.Now()
			sendErr := s.Send(sendCtx, msg)
			dur := d.clk.Since(start)

			rec := Receipt{
				SenderName: s.Name(),
				Channel:    s.Kind(),
				Delivered:  sendErr == nil,
				Duration:   dur,
			}
			if sendErr != nil {
				rec.Error = errx.FromContext(sendErr)
			}
			receipts[idx] = rec
		}(i, sender)
	}
	wg.Wait()
	return receipts, false, nil
}

func (d *Dispatcher) resolveSenders(msg Message) []Sender {
	d.mu.RLock()
	defer d.mu.RUnlock()

	seenNames := make(map[string]struct{})
	out := make([]Sender, 0, len(d.senders))
	for _, r := range d.rules {
		if !r.matches(msg) {
			continue
		}
		for _, name := range r.Senders {
			if _, dup := seenNames[name]; dup {
				continue
			}
			if s, ok := d.senders[name]; ok {
				seenNames[name] = struct{}{}
				out = append(out, s)
			}
		}
	}
	return out
}

func (d *Dispatcher) shouldSuppress(msg Message) bool {
	now := d.clk.Now()
	fullKey := msg.TenantID.String() + "|" + msg.DedupeKey

	d.dedupeMu.Lock()
	defer d.dedupeMu.Unlock()

	// Opportunistically sweep expired entries when map grows.
	if len(d.seen) > 512 {
		for k, exp := range d.seen {
			if !now.Before(exp) {
				delete(d.seen, k)
			}
		}
	}
	if exp, exists := d.seen[fullKey]; exists && now.Before(exp) {
		return true
	}
	d.seen[fullKey] = now.Add(d.dedupeWindow)
	return false
}
