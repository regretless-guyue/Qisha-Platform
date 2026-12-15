// Package pipeline implements Reconator-style DAG stage orchestration with
// explicit soft dependencies. A failed soft dependency passes its error to the
// downstream stage as context; a failed hard dependency blocks the stage.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type StageStatus string

const (
	StatusPending   StageStatus = "pending"
	StatusRunning   StageStatus = "running"
	StatusSucceeded StageStatus = "succeeded"
	StatusFailed    StageStatus = "failed"
	StatusBlocked   StageStatus = "blocked"
	StatusSkipped   StageStatus = "skipped"
)

type Dependency struct {
	Stage string
	Soft  bool
}

// StageInput carries the merged initial values and dependency outputs into a
// stage. Failed contains dependency stage names mapped to their error strings
// for soft dependencies (and can also include non-blocking upstream failures).
type StageInput struct {
	Pipeline  string
	Stage     string
	Values    map[string]any
	Upstream  map[string]map[string]any
	Failed    map[string]string
	StartedAt time.Time
}

type StageFunc func(ctx context.Context, in StageInput) (map[string]any, error)

type Stage struct {
	Name      string
	DependsOn []Dependency
	Run       StageFunc
	// Skip marks a stage as intentionally skipped. Skipped stages resolve
	// their outgoing dependencies with empty output instead of blocking them.
	Skip bool
}

type StageState struct {
	Status  StageStatus       `json:"status"`
	Output  map[string]any    `json:"output,omitempty"`
	Error   string            `json:"error,omitempty"`
	Started time.Time         `json:"started,omitempty"`
	Ended   time.Time         `json:"ended,omitempty"`
	Failed  map[string]string `json:"failed_dependencies,omitempty"`
}

type Result struct {
	Pipeline string                `json:"pipeline"`
	Success  bool                  `json:"success"`
	States   map[string]StageState `json:"states"`
	Order    []string              `json:"order"`
}

type Pipeline struct {
	Name        string
	Stages      []Stage
	MaxParallel int
}

func (p *Pipeline) Validate() error {
	if p == nil {
		return errors.New("pipeline is nil")
	}
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("pipeline name is required")
	}
	if len(p.Stages) == 0 {
		return errors.New("pipeline requires at least one stage")
	}
	if p.MaxParallel < 0 {
		return errors.New("max_parallel must not be negative")
	}
	byName := make(map[string]Stage, len(p.Stages))
	for _, stage := range p.Stages {
		if strings.TrimSpace(stage.Name) == "" {
			return errors.New("stage name is required")
		}
		if stage.Run == nil {
			return fmt.Errorf("stage %s has no handler", stage.Name)
		}
		if _, exists := byName[stage.Name]; exists {
			return fmt.Errorf("duplicate stage %q", stage.Name)
		}
		byName[stage.Name] = stage
	}
	for _, stage := range p.Stages {
		seen := map[string]bool{}
		for _, dep := range stage.DependsOn {
			if dep.Stage == stage.Name {
				return fmt.Errorf("stage %s depends on itself", stage.Name)
			}
			if _, ok := byName[dep.Stage]; !ok {
				return fmt.Errorf("stage %s depends on unknown stage %q", stage.Name, dep.Stage)
			}
			if seen[dep.Stage] {
				return fmt.Errorf("stage %s declares duplicate dependency %q", stage.Name, dep.Stage)
			}
			seen[dep.Stage] = true
		}
	}
	// DFS cycle detection over all stages.
	const (
		white = 0
		grey  = 1
		black = 2
	)
	color := make(map[string]int, len(p.Stages))
	var visit func(name string) error
	visit = func(name string) error {
		color[name] = grey
		for _, dep := range byName[name].DependsOn {
			switch color[dep.Stage] {
			case grey:
				return fmt.Errorf("cycle detected involving stage %q", dep.Stage)
			case white:
				if err := visit(dep.Stage); err != nil {
					return err
				}
			}
		}
		color[name] = black
		return nil
	}
	for _, stage := range p.Stages {
		if color[stage.Name] == white {
			if err := visit(stage.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

type stageResult struct {
	name   string
	output map[string]any
	err    error
}

// Run executes the DAG. Independent stages run concurrently up to MaxParallel
// (0 means unbounded). Failures do not stop the pipeline: hard dependents are
// blocked, soft dependents run with the failure visible in StageInput.Failed.
func (p *Pipeline) Run(ctx context.Context, initial map[string]any) (Result, error) {
	result := Result{Pipeline: ""}
	if p != nil {
		result.Pipeline = p.Name
		result.States = make(map[string]StageState, len(p.Stages))
	}
	if err := p.Validate(); err != nil {
		return result, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	byName := make(map[string]Stage, len(p.Stages))
	skipped := 0
	for _, stage := range p.Stages {
		byName[stage.Name] = stage
		result.States[stage.Name] = StageState{Status: StatusPending}
		result.Order = append(result.Order, stage.Name)
		if stage.Skip {
			now := time.Now().UTC()
			result.States[stage.Name] = StageState{Status: StatusSkipped, Started: now, Ended: now}
			skipped++
		}
	}
	// Deterministic processing order is the declaration order.
	order := append([]string(nil), result.Order...)
	results := make(chan stageResult, len(p.Stages))
	running := 0
	pending := len(p.Stages) - skipped

	launch := func(stage Stage, in StageInput) {
		go func() {
			output, err := invoke(ctx, stage, in)
			results <- stageResult{name: stage.Name, output: output, err: err}
		}()
	}

	for pending > 0 || running > 0 {
		launched := false
		for _, name := range order {
			state := result.States[name]
			if state.Status != StatusPending {
				continue
			}
			stage := byName[name]
			ready := true
			blocked := false
			blockedBy := ""
			failed := make(map[string]string)
			upstream := make(map[string]map[string]any)
			values := make(map[string]any, len(initial))
			for k, v := range initial {
				values[k] = v
			}
			for _, dep := range stage.DependsOn {
				depState := result.States[dep.Stage]
				switch depState.Status {
				case StatusSucceeded, StatusSkipped:
					upstream[dep.Stage] = copyMap(depState.Output)
					for k, v := range depState.Output {
						values[k] = v
					}
				case StatusPending, StatusRunning:
					ready = false
				case StatusFailed, StatusBlocked:
					if dep.Soft {
						failed[dep.Stage] = depState.Error
					} else {
						blocked = true
						blockedBy = fmt.Sprintf("%s (%s): %s", dep.Stage, depState.Status, depState.Error)
					}
				}
			}
			if blocked {
				state.Status = StatusBlocked
				state.Error = "blocked by hard dependency " + blockedBy
				state.Started = time.Now().UTC()
				state.Ended = state.Started
				result.States[name] = state
				pending--
				launched = true
				continue
			}
			if !ready {
				continue
			}
			if p.MaxParallel > 0 && running >= p.MaxParallel {
				continue
			}
			state.Status = StatusRunning
			state.Started = time.Now().UTC()
			state.Failed = failed
			result.States[name] = state
			pending--
			running++
			launched = true
			launch(stage, StageInput{
				Pipeline:  p.Name,
				Stage:     name,
				Values:    values,
				Upstream:  upstream,
				Failed:    failed,
				StartedAt: state.Started,
			})
		}
		if running > 0 {
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case res := <-results:
				running--
				state := result.States[res.name]
				state.Ended = time.Now().UTC()
				if res.err != nil {
					state.Status = StatusFailed
					state.Error = res.err.Error()
				} else {
					state.Status = StatusSucceeded
					state.Output = copyMap(res.output)
				}
				result.States[res.name] = state
			}
			continue
		}
		if pending > 0 && !launched {
			// Validate guarantees acyclicity, so this is defensive only.
			for _, name := range order {
				state := result.States[name]
				if state.Status == StatusPending {
					state.Status = StatusBlocked
					state.Error = "unresolvable dependency state"
					state.Started = time.Now().UTC()
					state.Ended = state.Started
					result.States[name] = state
					pending--
				}
			}
		}
	}
	var errs []error
	allOK := true
	for _, name := range order {
		state := result.States[name]
		if state.Status != StatusSucceeded && state.Status != StatusSkipped {
			allOK = false
			errs = append(errs, fmt.Errorf("stage %s %s: %s", name, state.Status, state.Error))
		}
	}
	result.Success = allOK
	if len(errs) > 0 {
		return result, errors.Join(errs...)
	}
	return result, nil
}

func invoke(ctx context.Context, stage Stage, in StageInput) (out map[string]any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			out = nil
			err = fmt.Errorf("stage %s panicked: %v", stage.Name, recovered)
		}
	}()
	return stage.Run(ctx, in)
}

func copyMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = copyValue(v)
	}
	return out
}

func copyValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = copyValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = copyValue(item)
		}
		return out
	case []string:
		return append([]string(nil), value...)
	default:
		return v
	}
}

// TopologicalOrder returns a deterministic topological order, useful for
// diagnostics and tests. Soft and hard dependencies both constrain order; the
// distinction matters only when a dependency fails.
func (p *Pipeline) TopologicalOrder() ([]string, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	byName := make(map[string]Stage, len(p.Stages))
	for _, stage := range p.Stages {
		byName[stage.Name] = stage
	}
	visited := make(map[string]bool, len(p.Stages))
	order := make([]string, 0, len(p.Stages))
	var visit func(string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		deps := append([]Dependency(nil), byName[name].DependsOn...)
		sort.SliceStable(deps, func(i, j int) bool { return deps[i].Stage < deps[j].Stage })
		for _, dep := range deps {
			visit(dep.Stage)
		}
		order = append(order, name)
	}
	for _, stage := range p.Stages {
		visit(stage.Name)
	}
	return order, nil
}

// WaitGroup helper retained for callers that want to fan-out independent
// cleanup tasks alongside a pipeline.
func FanOut(ctx context.Context, n int, fn func(ctx context.Context, index int) error) []error {
	if n <= 0 {
		return nil
	}
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(index int) {
			defer wg.Done()
			if ctx != nil {
				select {
				case <-ctx.Done():
					errs[index] = ctx.Err()
					return
				default:
				}
			}
			errs[index] = fn(ctx, index)
		}(i)
	}
	wg.Wait()
	var out []error
	for _, err := range errs {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}
