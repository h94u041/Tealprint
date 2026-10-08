// Package capability is the registry of pluggable implementations. Several
// implementations of one kind can be installed at once; which one is active is
// recorded as an event, so switching is reversible (spec 3.4).
package capability

import (
	"fmt"
	"sort"
	"sync"
)

// Kinds of capabilities known to the core. New kinds can be added freely.
const (
	KindStore     = "store"
	KindResolver  = "resolver"
	KindBuilder   = "builder"
	KindLLM       = "llm"
	KindRetrieval = "retrieval"
	KindLayout    = "layout"
)

// Gate decides whether an implementation may be enabled. The license module
// plugs in here later; the core never knows which features are paid.
type Gate func(kind, name string) bool

// Registry holds implementations by kind and name.
type Registry struct {
	mu    sync.RWMutex
	impls map[string]map[string]any
	gate  Gate
}

// NewRegistry returns an empty registry that allows everything.
func NewRegistry() *Registry {
	return &Registry{impls: map[string]map[string]any{}, gate: func(string, string) bool { return true }}
}

// SetGate replaces the entitlement gate.
func (r *Registry) SetGate(g Gate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gate = g
}

// Register installs an implementation. Names are unique per kind.
func (r *Registry) Register(kind, name string, impl any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.impls[kind] == nil {
		r.impls[kind] = map[string]any{}
	}
	if _, ok := r.impls[kind][name]; ok {
		return fmt.Errorf("capability: %s/%s already registered", kind, name)
	}
	r.impls[kind][name] = impl
	return nil
}

// Get returns an installed implementation that the gate allows.
func (r *Registry) Get(kind, name string) (any, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	impl, ok := r.impls[kind][name]
	if !ok {
		return nil, fmt.Errorf("capability: %s/%s not installed", kind, name)
	}
	if !r.gate(kind, name) {
		return nil, fmt.Errorf("capability: %s/%s not enabled by license", kind, name)
	}
	return impl, nil
}

// Names lists installed implementations of a kind.
func (r *Registry) Names(kind string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.impls[kind]))
	for n := range r.impls[kind] {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
