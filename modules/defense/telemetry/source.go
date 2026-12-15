package telemetry

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Record is a source-neutral raw event record. Plugins convert these into
// OCSF events via a Normalizer.
type Record map[string]any

type Source interface {
	Name() string
	Fetch(ctx context.Context) ([]Record, error)
}

type Normalizer interface {
	Normalize(ctx context.Context, record Record) (Event, error)
}

type NormalizerFunc func(ctx context.Context, record Record) (Event, error)

func (f NormalizerFunc) Normalize(ctx context.Context, record Record) (Event, error) {
	return f(ctx, record)
}

type SourceRegistry struct {
	mu      sync.RWMutex
	sources map[string]Source
}

func NewSourceRegistry() *SourceRegistry {
	return &SourceRegistry{sources: make(map[string]Source)}
}

func (r *SourceRegistry) Register(source Source) error {
	if source == nil {
		return errors.New("telemetry source is nil")
	}
	name := strings.TrimSpace(source.Name())
	if name == "" {
		return errors.New("telemetry source name is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sources[name]; exists {
		return fmt.Errorf("telemetry source %q already registered", name)
	}
	r.sources[name] = source
	return nil
}

func (r *SourceRegistry) Get(name string) (Source, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	source, ok := r.sources[strings.TrimSpace(name)]
	return source, ok
}

func (r *SourceRegistry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.sources))
	for name := range r.sources {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Pipeline fetches a source, normalizes every record and rejects invalid
// OCSF events while preserving successful records.
type Pipeline struct {
	Source     Source
	Normalizer Normalizer
	MaxEvents  int
}

type CollectResult struct {
	Events []Event  `json:"events"`
	Errors []string `json:"errors,omitempty"`
}

func (p *Pipeline) Collect(ctx context.Context) (CollectResult, error) {
	if p == nil || p.Source == nil {
		return CollectResult{}, errors.New("telemetry pipeline: source is required")
	}
	if p.Normalizer == nil {
		return CollectResult{}, errors.New("telemetry pipeline: normalizer is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	records, err := p.Source.Fetch(ctx)
	if err != nil {
		return CollectResult{}, fmt.Errorf("telemetry source %s: %w", p.Source.Name(), err)
	}
	result := CollectResult{}
	for index, record := range records {
		if p.MaxEvents > 0 && len(result.Events) >= p.MaxEvents {
			break
		}
		event, err := p.Normalizer.Normalize(ctx, record)
		if err == nil {
			err = event.Validate()
		}
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("record %d: %v", index, err))
			continue
		}
		result.Events = append(result.Events, event)
	}
	return result, nil
}
