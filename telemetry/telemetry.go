// Package telemetry defines a zero-dependency tracing and metrics SPI with both
// zero-allocation Noop defaults and an in-memory snapshot provider for node
// health heartbeats and MyGo live telemetry dashboards.
package telemetry

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zakotixera/tix-shared/ctxmeta"
)

// Attr is a lightweight key-value telemetry label.
type Attr struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// KV constructs a telemetry Attr.
func KV(key, value string) Attr { return Attr{Key: key, Value: value} }

// Provider exposes tracing and metric instruments without forcing OpenTelemetry
// transitive dependencies onto lightweight SPI adapters or MyGo clients.
type Provider interface {
	Tracer(scope string) Tracer
	Meter(scope string) Meter
}

// Tracer starts execution spans.
type Tracer interface {
	Start(ctx context.Context, name string, attrs ...Attr) (context.Context, Span)
}

// Span tracks an in-flight operation.
type Span interface {
	SetAttr(attrs ...Attr)
	RecordError(err error)
	End()
}

// Meter constructs numeric instruments.
type Meter interface {
	Counter(name string) Counter
	Gauge(name string) Gauge
	Histogram(name string) Histogram
}

type Counter interface {
	Add(delta int64, attrs ...Attr)
}

type Gauge interface {
	Set(value float64, attrs ...Attr)
}

type Histogram interface {
	Record(value float64, attrs ...Attr)
}

// NoopProvider returns a zero-overhead telemetry provider.
func NoopProvider() Provider { return noopProvider{} }

type (
	noopProvider struct{}
	noopTracer   struct{}
	noopSpan     struct{}
	noopMeter    struct{}
	noopMetric   struct{}
)

func (noopProvider) Tracer(string) Tracer { return noopTracer{} }
func (noopProvider) Meter(string) Meter   { return noopMeter{} }
func (noopTracer) Start(ctx context.Context, _ string, _ ...Attr) (context.Context, Span) {
	return ctx, noopSpan{}
}
func (noopSpan) SetAttr(...Attr)             {}
func (noopSpan) RecordError(error)           {}
func (noopSpan) End()                        {}
func (noopMeter) Counter(string) Counter     { return noopMetric{} }
func (noopMeter) Gauge(string) Gauge         { return noopMetric{} }
func (noopMeter) Histogram(string) Histogram { return noopMetric{} }
func (noopMetric) Add(int64, ...Attr)        {}
func (noopMetric) Set(float64, ...Attr)      {}
func (noopMetric) Record(float64, ...Attr)   {}

// HistogramSnapshot summarizes observed distribution statistics.
type HistogramSnapshot struct {
	Count int64   `json:"count"`
	Sum   float64 `json:"sum"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Mean  float64 `json:"mean"`
}

// SpanRecord captures a completed span in MemoryProvider.
type SpanRecord struct {
	Scope    string        `json:"scope"`
	Name     string        `json:"name"`
	TraceID  string        `json:"trace_id"`
	SpanID   string        `json:"span_id"`
	Start    time.Time     `json:"start"`
	Duration time.Duration `json:"duration"`
	Error    string        `json:"error,omitempty"`
	Attrs    []Attr        `json:"attrs,omitempty"`
}

// Snapshot contains an atomic point-in-time view of all recorded metrics and recent spans.
type Snapshot struct {
	Counters   map[string]int64             `json:"counters"`
	Gauges     map[string]float64           `json:"gauges"`
	Histograms map[string]HistogramSnapshot `json:"histograms"`
	Spans      []SpanRecord                 `json:"spans"`
}

// MemoryProvider aggregates counters, gauges, histograms, and recent spans in memory.
type MemoryProvider struct {
	mu         sync.RWMutex
	counters   map[string]*atomic.Int64
	gauges     map[string]*gaugeCell
	histograms map[string]*histCell

	spanMu   sync.Mutex
	maxSpans int
	spans    []SpanRecord
}

type gaugeCell struct {
	bits atomic.Uint64
}

type histCell struct {
	mu    sync.Mutex
	count int64
	sum   float64
	min   float64
	max   float64
}

// NewMemoryProvider creates a thread-safe in-memory telemetry collector.
func NewMemoryProvider(maxRetainedSpans int) *MemoryProvider {
	if maxRetainedSpans <= 0 {
		maxRetainedSpans = 256
	}
	return &MemoryProvider{
		counters:   make(map[string]*atomic.Int64),
		gauges:     make(map[string]*gaugeCell),
		histograms: make(map[string]*histCell),
		maxSpans:   maxRetainedSpans,
		spans:      make([]SpanRecord, 0, maxRetainedSpans),
	}
}

func (m *MemoryProvider) Tracer(scope string) Tracer {
	return &memTracer{p: m, scope: scope}
}

func (m *MemoryProvider) Meter(scope string) Meter {
	return &memMeter{p: m, scope: scope}
}

// Snapshot exports all accumulated metrics and recent spans.
func (m *MemoryProvider) Snapshot() Snapshot {
	m.mu.RLock()
	counters := make(map[string]int64, len(m.counters))
	for k, c := range m.counters {
		counters[k] = c.Load()
	}
	gauges := make(map[string]float64, len(m.gauges))
	for k, g := range m.gauges {
		gauges[k] = math.Float64frombits(g.bits.Load())
	}
	hists := make(map[string]HistogramSnapshot, len(m.histograms))
	for k, h := range m.histograms {
		h.mu.Lock()
		mean := 0.0
		if h.count > 0 {
			mean = h.sum / float64(h.count)
		}
		hists[k] = HistogramSnapshot{
			Count: h.count,
			Sum:   h.sum,
			Min:   h.min,
			Max:   h.max,
			Mean:  mean,
		}
		h.mu.Unlock()
	}
	m.mu.RUnlock()

	m.spanMu.Lock()
	spans := slices.Clone(m.spans)
	m.spanMu.Unlock()

	return Snapshot{
		Counters:   counters,
		Gauges:     gauges,
		Histograms: hists,
		Spans:      spans,
	}
}

type memTracer struct {
	p     *MemoryProvider
	scope string
}

func (t *memTracer) Start(ctx context.Context, name string, attrs ...Attr) (context.Context, Span) {
	childCtx, meta := ctxmeta.NewChildSpan(ctx)
	return childCtx, &memSpan{
		p:       t.p,
		scope:   t.scope,
		name:    name,
		traceID: meta.TraceID,
		spanID:  meta.SpanID,
		start:   time.Now(),
		attrs:   slices.Clone(attrs),
	}
}

type memSpan struct {
	p       *MemoryProvider
	scope   string
	name    string
	traceID string
	spanID  string
	start   time.Time

	mu    sync.Mutex
	ended bool
	err   string
	attrs []Attr
}

func (s *memSpan) SetAttr(attrs ...Attr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.attrs = append(s.attrs, attrs...)
	}
}

func (s *memSpan) RecordError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.err = err.Error()
	}
}

func (s *memSpan) End() {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	rec := SpanRecord{
		Scope:    s.scope,
		Name:     s.name,
		TraceID:  s.traceID,
		SpanID:   s.spanID,
		Start:    s.start,
		Duration: time.Since(s.start),
		Error:    s.err,
		Attrs:    slices.Clone(s.attrs),
	}
	s.mu.Unlock()

	s.p.spanMu.Lock()
	if len(s.p.spans) >= s.p.maxSpans {
		copy(s.p.spans, s.p.spans[1:])
		s.p.spans[len(s.p.spans)-1] = rec
	} else {
		s.p.spans = append(s.p.spans, rec)
	}
	s.p.spanMu.Unlock()
}

type memMeter struct {
	p     *MemoryProvider
	scope string
}

func (m *memMeter) Counter(name string) Counter {
	return &memCounter{p: m.p, base: m.scope + "." + name}
}

func (m *memMeter) Gauge(name string) Gauge {
	return &memGauge{p: m.p, base: m.scope + "." + name}
}

func (m *memMeter) Histogram(name string) Histogram {
	return &memHistogram{p: m.p, base: m.scope + "." + name}
}

type memCounter struct {
	p    *MemoryProvider
	base string
}

func (c *memCounter) Add(delta int64, attrs ...Attr) {
	key := metricKey(c.base, attrs)
	c.p.mu.RLock()
	cell, ok := c.p.counters[key]
	c.p.mu.RUnlock()
	if !ok {
		c.p.mu.Lock()
		cell, ok = c.p.counters[key]
		if !ok {
			cell = &atomic.Int64{}
			c.p.counters[key] = cell
		}
		c.p.mu.Unlock()
	}
	cell.Add(delta)
}

type memGauge struct {
	p    *MemoryProvider
	base string
}

func (g *memGauge) Set(value float64, attrs ...Attr) {
	key := metricKey(g.base, attrs)
	g.p.mu.RLock()
	cell, ok := g.p.gauges[key]
	g.p.mu.RUnlock()
	if !ok {
		g.p.mu.Lock()
		cell, ok = g.p.gauges[key]
		if !ok {
			cell = &gaugeCell{}
			g.p.gauges[key] = cell
		}
		g.p.mu.Unlock()
	}
	cell.bits.Store(math.Float64bits(value))
}

type memHistogram struct {
	p    *MemoryProvider
	base string
}

func (h *memHistogram) Record(value float64, attrs ...Attr) {
	key := metricKey(h.base, attrs)
	h.p.mu.RLock()
	cell, ok := h.p.histograms[key]
	h.p.mu.RUnlock()
	if !ok {
		h.p.mu.Lock()
		cell, ok = h.p.histograms[key]
		if !ok {
			cell = &histCell{}
			h.p.histograms[key] = cell
		}
		h.p.mu.Unlock()
	}
	cell.mu.Lock()
	if cell.count == 0 {
		cell.min = value
		cell.max = value
	} else {
		if value < cell.min {
			cell.min = value
		}
		if value > cell.max {
			cell.max = value
		}
	}
	cell.count++
	cell.sum += value
	cell.mu.Unlock()
}

func metricKey(base string, attrs []Attr) string {
	if len(attrs) == 0 {
		return base
	}
	sorted := slices.Clone(attrs)
	slices.SortFunc(sorted, func(a, b Attr) int {
		return strings.Compare(a.Key, b.Key)
	})
	var b strings.Builder
	b.WriteString(base)
	b.WriteByte('{')
	for i, a := range sorted {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Value)
	}
	b.WriteByte('}')
	return b.String()
}
