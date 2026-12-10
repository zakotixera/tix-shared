package acl

import (
	"slices"
	"sync"
	"time"
)

// DriftKind classifies upstream contract anomalies observed by the Anti-Corruption Layer.
type DriftKind string

const (
	DriftUnknownBusinessCode DriftKind = "unknown_business_code"
	DriftUnknownEnumValue    DriftKind = "unknown_enum_value"
	DriftMissingField        DriftKind = "missing_expected_field"
	DriftFallbackCoercion    DriftKind = "fallback_type_coercion"
	DriftRiskHeaderIntercept DriftKind = "risk_header_intercept"
)

// DriftAnomaly records a non-fatal or newly encountered upstream contract deviation
// so telemetry and apimesh corpus maintainers detect platform changes immediately.
type DriftAnomaly struct {
	Platform  string    `json:"platform"`
	Endpoint  string    `json:"endpoint"`
	Kind      DriftKind `json:"kind"`
	Field     string    `json:"field,omitempty"`
	RawValue  string    `json:"raw_value,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	Count     uint64    `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// DriftCollector deduplicates and retains distinct upstream contract anomalies in memory.
type DriftCollector struct {
	mu       sync.Mutex
	maxItems int
	index    map[string]int
	items    []DriftAnomaly
	onFirst  func(DriftAnomaly)
}

// NewDriftCollector creates a bounded deduplicating DriftCollector.
// Optional onFirst fires only the first time a unique (Platform, Endpoint, Kind, Field, RawValue) tuple appears.
func NewDriftCollector(maxDistinct int, onFirst func(DriftAnomaly)) *DriftCollector {
	if maxDistinct <= 0 {
		maxDistinct = 256
	}
	return &DriftCollector{
		maxItems: maxDistinct,
		index:    make(map[string]int),
		items:    make([]DriftAnomaly, 0, 32),
		onFirst:  onFirst,
	}
}

// Record logs an observed upstream contract deviation, incrementing Count if already known.
func (c *DriftCollector) Record(a DriftAnomaly) {
	if c == nil {
		return
	}
	now := a.LastSeen
	if now.IsZero() {
		now = time.Now().UTC()
	}
	key := a.Platform + "|" + a.Endpoint + "|" + string(a.Kind) + "|" + a.Field + "|" + a.RawValue

	var notifyFn func(DriftAnomaly)
	var firstCopy DriftAnomaly

	c.mu.Lock()
	if idx, exists := c.index[key]; exists {
		c.items[idx].Count++
		c.items[idx].LastSeen = now
		c.mu.Unlock()
		return
	}

	a.Count = 1
	a.FirstSeen = now
	a.LastSeen = now
	if len(c.items) < c.maxItems {
		c.index[key] = len(c.items)
		c.items = append(c.items, a)
	}
	notifyFn = c.onFirst
	firstCopy = a
	c.mu.Unlock()

	if notifyFn != nil {
		notifyFn(firstCopy)
	}
}

// Snapshot returns a copy of all distinct recorded upstream drift anomalies.
func (c *DriftCollector) Snapshot() []DriftAnomaly {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.items)
}
