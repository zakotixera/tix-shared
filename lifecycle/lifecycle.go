// Package lifecycle coordinates dependency-ordered component startup, automatic
// rollback on partial boot failures, reverse-order bounded graceful shutdown,
// and aggregated liveness/readiness health probing for tix services, worker
// nodes, and MyGo background engines.
package lifecycle

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/errx"
)

// HealthState summarizes operational readiness of a component or entire process.
type HealthState string

const (
	HealthHealthy   HealthState = "healthy"
	HealthDegraded  HealthState = "degraded"
	HealthUnhealthy HealthState = "unhealthy"
)

// ComponentHealth reports one component's live status.
type ComponentHealth struct {
	Name    string        `json:"name"`
	State   HealthState   `json:"state"`
	Detail  string        `json:"detail,omitempty"`
	Latency time.Duration `json:"latency"`
}

// HealthReport aggregates all registered component probes for `/healthz` or `/readyz`.
type HealthReport struct {
	Overall    HealthState       `json:"overall"`
	Components []ComponentHealth `json:"components"`
	CheckedAt  time.Time         `json:"checked_at"`
}

// Component is a managed runtime subsystem (HTTP server, node stream, clock syncer, worker pool).
type Component interface {
	Name() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// HealthProber may be optionally implemented by a Component to participate in CheckHealth.
type HealthProber interface {
	ProbeHealth(ctx context.Context) (HealthState, string)
}

// FuncComponent adapts plain closures into a managed Component + optional HealthProber.
type FuncComponent struct {
	ComponentName string
	OnStart       func(ctx context.Context) error
	OnStop        func(ctx context.Context) error
	OnProbe       func(ctx context.Context) (HealthState, string)
}

func (f FuncComponent) Name() string { return f.ComponentName }

func (f FuncComponent) Start(ctx context.Context) error {
	if f.OnStart == nil {
		return nil
	}
	return f.OnStart(ctx)
}

func (f FuncComponent) Stop(ctx context.Context) error {
	if f.OnStop == nil {
		return nil
	}
	return f.OnStop(ctx)
}

func (f FuncComponent) ProbeHealth(ctx context.Context) (state HealthState, detail string) {
	if f.OnProbe == nil {
		return HealthHealthy, "ok"
	}
	return f.OnProbe(ctx)
}

// Manager orchestrates ordered startup, reverse-order shutdown, and health aggregation.
type Manager struct {
	mu         sync.Mutex
	components []Component
	started    []Component
}

// NewManager constructs a lifecycle Manager over components in dependency boot order.
func NewManager(components ...Component) *Manager {
	m := &Manager{}
	for _, c := range components {
		if c != nil {
			m.components = append(m.components, c)
		}
	}
	return m
}

// Register appends a Component before Start is called.
func (m *Manager) Register(c Component) {
	if c == nil {
		return
	}
	m.mu.Lock()
	m.components = append(m.components, c)
	m.mu.Unlock()
}

// Start boots all registered components sequentially. If any component fails to
// start, previously started components are stopped in reverse order before returning.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if len(m.started) > 0 {
		m.mu.Unlock()
		return errx.New(errx.CodeConflict, "lifecycle: manager already started")
	}
	list := make([]Component, len(m.components))
	copy(list, m.components)
	m.mu.Unlock()

	startedNow := make([]Component, 0, len(list))
	for _, c := range list {
		if err := c.Start(ctx); err != nil {
			rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			for i := len(startedNow) - 1; i >= 0; i-- {
				_ = startedNow[i].Stop(rollbackCtx)
			}
			cancel()
			return errx.Wrap(err, errx.CodeInternal, "lifecycle: failed to start component "+c.Name())
		}
		startedNow = append(startedNow, c)
	}

	m.mu.Lock()
	m.started = startedNow
	m.mu.Unlock()
	return nil
}

// Shutdown stops all started components in strict reverse boot order.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	toStop := m.started
	m.started = nil
	m.mu.Unlock()

	var errs []error
	for i := len(toStop) - 1; i >= 0; i-- {
		if err := toStop[i].Stop(ctx); err != nil {
			errs = append(errs, errx.Wrap(err, errx.CodeInternal, "lifecycle: stop "+toStop[i].Name()))
		}
	}
	return errors.Join(errs...)
}

// CheckHealth evaluates all registered components and computes the worst-case overall status.
func (m *Manager) CheckHealth(ctx context.Context) HealthReport {
	m.mu.Lock()
	list := make([]Component, len(m.components))
	copy(list, m.components)
	m.mu.Unlock()

	overall := HealthHealthy
	results := make([]ComponentHealth, 0, len(list))

	for _, c := range list {
		start := time.Now()
		state := HealthHealthy
		detail := "ok"
		if prober, ok := c.(HealthProber); ok {
			state, detail = prober.ProbeHealth(ctx)
		}
		results = append(results, ComponentHealth{
			Name:    c.Name(),
			State:   state,
			Detail:  detail,
			Latency: time.Since(start),
		})
		if state == HealthUnhealthy {
			overall = HealthUnhealthy
		} else if state == HealthDegraded && overall == HealthHealthy {
			overall = HealthDegraded
		}
	}

	return HealthReport{
		Overall:    overall,
		Components: results,
		CheckedAt:  time.Now().UTC(),
	}
}
