package spi

import (
	"slices"
	"strings"
	"sync"

	"github.com/zakotixera/tix-shared/errx"
)

// Factory instantiates a configured Provider instance.
type Factory func(cfg ProviderConfig) (Provider, error)

type entry struct {
	desc    Descriptor
	factory Factory
}

// Registry is a thread-safe catalog of platform SPI adapter factories.
type Registry struct {
	mu      sync.RWMutex
	entries map[string]entry
}

// NewRegistry creates an isolated platform adapter Registry.
func NewRegistry() *Registry {
	return &Registry{
		entries: make(map[string]entry),
	}
}

// DefaultRegistry is the process-wide Registry used by blank-import (`import _`) adapter plugins.
var DefaultRegistry = NewRegistry()

// Register validates desc and binds factory in the DefaultRegistry.
func Register(desc Descriptor, factory Factory) error {
	return DefaultRegistry.Register(desc, factory)
}

// MustRegister calls Register on DefaultRegistry and panics on error (intended for package init()).
func MustRegister(desc Descriptor, factory Factory) {
	if err := Register(desc, factory); err != nil {
		panic(err)
	}
}

// Register validates desc and binds factory under desc.ID.
func (r *Registry) Register(desc Descriptor, factory Factory) error {
	if err := desc.Validate(); err != nil {
		return err
	}
	if factory == nil {
		return errx.New(errx.CodeInvalidArgument, "spi: nil provider factory")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.entries[desc.ID]; exists {
		return errx.Errorf(errx.CodeAlreadyExists, "spi: provider %q is already registered", desc.ID)
	}
	cp := desc
	cp.Hosts = slices.Clone(desc.Hosts)
	r.entries[desc.ID] = entry{desc: cp, factory: factory}
	return nil
}

// Has reports whether platformID is registered.
func (r *Registry) Has(platformID string) bool {
	r.mu.RLock()
	_, ok := r.entries[platformID]
	r.mu.RUnlock()
	return ok
}

// Descriptors returns all registered platform Descriptors sorted deterministically by ID.
func (r *Registry) Descriptors() []Descriptor {
	r.mu.RLock()
	out := make([]Descriptor, 0, len(r.entries))
	for _, e := range r.entries {
		cp := e.desc
		cp.Hosts = slices.Clone(e.desc.Hosts)
		out = append(out, cp)
	}
	r.mu.RUnlock()

	slices.SortFunc(out, func(a, b Descriptor) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Open instantiates the named platform Provider with cfg.
func (r *Registry) Open(platformID string, cfg ProviderConfig) (Provider, error) {
	r.mu.RLock()
	e, ok := r.entries[platformID]
	r.mu.RUnlock()
	if !ok {
		return nil, errx.Errorf(errx.CodeNotFound, "spi: unknown platform provider %q", platformID)
	}
	p, err := e.factory(cfg)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errx.Errorf(errx.CodeInternal, "spi: factory for %q returned nil Provider", platformID)
	}
	return p, nil
}
