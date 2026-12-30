// Package core defines the module contracts and registry that let ANON add
// collectors and analyzers without changing the orchestration engine.
package core

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/lunalully/anon-/pkg/models"
)

// Collector is a collection module. Each module receives one normalized
// target and returns structured evidence, per-source outcomes and notes.
// Implementations must honor ctx cancellation, bound their own fan-out and
// never panic on malformed upstream data.
type Collector interface {
	Info() models.ModuleInfo
	Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error)
}

// Analyzer transforms a completed investigation (for example, into scored
// relationships). Analyzers do not perform network collection.
type Analyzer interface {
	Info() models.ModuleInfo
	Analyze(inv *models.Investigation) []models.Relationship
}

// SiteCatalog is an optional interface implemented by collectors that accept
// named site filters (for example the username manifest). The planner uses it
// to reject unknown --site values before an investigation starts.
type SiteCatalog interface {
	KnowsSite(name string) bool
}

// Registry stores collectors and analyzers in registration order.
type Registry struct {
	mu             sync.RWMutex
	collectors     map[string]Collector
	collectorOrder []string
	analyzers      map[string]Analyzer
	analyzerOrder  []string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		collectors: map[string]Collector{},
		analyzers:  map[string]Analyzer{},
	}
}

// RegisterCollector adds a collector; duplicate IDs are rejected.
func (r *Registry) RegisterCollector(c Collector) error {
	if c == nil {
		return errors.New("collector is nil")
	}
	id := c.Info().ID
	if id == "" {
		return errors.New("collector has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.collectors[id]; exists {
		return fmt.Errorf("collector %q already registered", id)
	}
	if _, exists := r.analyzers[id]; exists {
		return fmt.Errorf("module ID %q already registered as analyzer", id)
	}
	r.collectors[id] = c
	r.collectorOrder = append(r.collectorOrder, id)
	return nil
}

// RegisterAnalyzer adds an analyzer; duplicate IDs are rejected.
func (r *Registry) RegisterAnalyzer(a Analyzer) error {
	if a == nil {
		return errors.New("analyzer is nil")
	}
	id := a.Info().ID
	if id == "" {
		return errors.New("analyzer has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.analyzers[id]; exists {
		return fmt.Errorf("analyzer %q already registered", id)
	}
	if _, exists := r.collectors[id]; exists {
		return fmt.Errorf("module ID %q already registered as collector", id)
	}
	r.analyzers[id] = a
	r.analyzerOrder = append(r.analyzerOrder, id)
	return nil
}

// Collector returns a registered collector by ID.
func (r *Registry) Collector(id string) (Collector, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.collectors[id]
	return c, ok
}

// Analyzer returns a registered analyzer by ID.
func (r *Registry) Analyzer(id string) (Analyzer, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.analyzers[id]
	return a, ok
}

// Collectors returns collectors in registration order.
func (r *Registry) Collectors() []Collector {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Collector, 0, len(r.collectorOrder))
	for _, id := range r.collectorOrder {
		out = append(out, r.collectors[id])
	}
	return out
}

// Infos returns collector metadata followed by analyzer metadata.
func (r *Registry) Infos() []models.ModuleInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]models.ModuleInfo, 0, len(r.collectorOrder)+len(r.analyzerOrder))
	for _, id := range r.collectorOrder {
		out = append(out, r.collectors[id].Info())
	}
	for _, id := range r.analyzerOrder {
		out = append(out, r.analyzers[id].Info())
	}
	return out
}

// Info returns metadata for one registered module.
func (r *Registry) Info(id string) (models.ModuleInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if c, ok := r.collectors[id]; ok {
		return c.Info(), true
	}
	if a, ok := r.analyzers[id]; ok {
		return a.Info(), true
	}
	return models.ModuleInfo{}, false
}
