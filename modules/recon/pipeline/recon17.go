package pipeline

import (
	"context"
	"fmt"
	"sync"
)

// Recon17Stages is the canonical 17-stage reconnaissance workflow inspired by
// Reconator v2. Every stage has explicit soft or hard dependencies and runs
// through the generic DAG pipeline. Downstream handlers consume upstream
// outputs through StageInput and can choose to skip redundant work when the
// asset ledger already proves an asset exists.
var Recon17Stages = []string{
	"scope", "seed_resolution", "subdomain_enum", "dns_resolution", "port_scan",
	"service_fingerprint", "http_probe", "tech_fingerprint", "crawl", "url_collect",
	"js_analysis", "param_discovery", "api_discovery", "secret_scan", "vuln_scan",
	"osint_assets", "graph_export",
}

func reconDependencies() map[string][]Dependency {
	soft := func(name string) Dependency { return Dependency{Stage: name, Soft: true} }
	hard := func(name string) Dependency { return Dependency{Stage: name, Soft: false} }
	return map[string][]Dependency{
		"scope":               nil,
		"seed_resolution":     {soft("scope")},
		"subdomain_enum":      {soft("scope"), soft("seed_resolution")},
		"dns_resolution":      {soft("scope"), soft("subdomain_enum")},
		"port_scan":           {soft("dns_resolution"), soft("subdomain_enum")},
		"service_fingerprint": {hard("port_scan")},
		"http_probe":          {soft("port_scan"), soft("subdomain_enum")},
		"tech_fingerprint":    {soft("http_probe")},
		"crawl":               {soft("http_probe")},
		"url_collect":         {soft("crawl"), soft("http_probe")},
		"js_analysis":         {soft("crawl"), soft("url_collect")},
		"param_discovery":     {soft("url_collect"), soft("crawl")},
		"api_discovery":       {soft("js_analysis"), soft("param_discovery")},
		"secret_scan":         {soft("js_analysis"), soft("url_collect")},
		"vuln_scan":           {soft("tech_fingerprint"), soft("param_discovery"), soft("api_discovery"), soft("secret_scan")},
		"osint_assets":        {soft("scope"), soft("subdomain_enum")},
		"graph_export":        {soft("vuln_scan"), soft("osint_assets"), soft("service_fingerprint"), soft("tech_fingerprint")},
	}
}

func defaultReconStage(name string) StageFunc {
	return func(_ context.Context, in StageInput) (map[string]any, error) {
		return map[string]any{"stage": in.Stage, "executed": true}, nil
	}
}

// BuildReconPipeline constructs the 17-stage pipeline. handlers may replace any
// stage handler; nil handlers use a no-op handler that lets the DAG be used as
// a scaffold or tested without running external tools.
func BuildReconPipeline(handlers map[string]StageFunc, skip map[string]bool, maxParallel int) *Pipeline {
	deps := reconDependencies()
	stages := make([]Stage, 0, len(Recon17Stages))
	for _, name := range Recon17Stages {
		handler := handlers[name]
		if handler == nil {
			handler = defaultReconStage(name)
		}
		stages = append(stages, Stage{
			Name: name, DependsOn: deps[name], Run: handler, Skip: skip[name],
		})
	}
	return &Pipeline{Name: "recon17", Stages: stages, MaxParallel: maxParallel}
}

// ReconOptions controls a single reconnaissance run.
type ReconOptions struct {
	// Skip marks stages as intentionally skipped. Skipped stages resolve
	// downstream dependencies with empty output.
	Skip map[string]bool
	// Rerun, when non-empty, re-executes selected stages while reusing cached
	// outputs from Previous for other stages that previously succeeded.
	Rerun []string
	// Previous carries the last successful run result for rerun caching.
	Previous *Result
	// MaxParallel bounds concurrency; 0 means unbounded.
	MaxParallel int
}

// ReconRunner wraps the 17-stage DAG with a shared asset ledger and rerun
// support. It is safe for concurrent run calls.
type ReconRunner struct {
	mu       sync.Mutex
	handlers map[string]StageFunc
	ledger   *AssetLedger
	last     *Result
}

func NewReconRunner(handlers map[string]StageFunc) *ReconRunner {
	return &ReconRunner{handlers: handlers, ledger: NewAssetLedger()}
}

func (r *ReconRunner) Ledger() *AssetLedger {
	if r == nil {
		return nil
	}
	return r.ledger
}

func (r *ReconRunner) Last() *Result {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		return nil
	}
	copyResult := *r.last
	return &copyResult
}

// Run executes the recon pipeline, then ingests "assets" from every succeeded
// stage into the shared ledger. Failed soft dependencies do not block the
// pipeline; hard failures mark dependents blocked and are recorded in
// Result.States with Result.Success=false. Only context cancellation returns an
// error, so callers can consume partial reconnaissance results.
func (r *ReconRunner) Run(ctx context.Context, initial map[string]any, opts ReconOptions) (Result, error) {
	if r == nil {
		return Result{}, fmt.Errorf("recon runner is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	rerun := make(map[string]bool, len(opts.Rerun))
	for _, name := range opts.Rerun {
		rerun[name] = true
	}
	useCache := len(rerun) > 0
	previous := opts.Previous
	if useCache && previous == nil {
		previous = r.last
	}
	handlers := make(map[string]StageFunc, len(r.handlers))
	for name, handler := range r.handlers {
		handlers[name] = handler
	}
	if useCache && previous != nil {
		for name, state := range previous.States {
			if state.Status != StatusSucceeded || rerun[name] {
				continue
			}
			cached := copyMap(state.Output)
			stale := name
			handlers[stale] = func(context.Context, StageInput) (map[string]any, error) {
				return copyMap(cached), nil
			}
		}
	}
	pipeline := BuildReconPipeline(handlers, opts.Skip, opts.MaxParallel)
	result, err := pipeline.Run(ctx, initial)
	if err != nil && ctx.Err() != nil {
		return result, err
	}
	// Stage failures and hard-dependency blocks are recorded in Result.States
	// and reflected in Result.Success; they are partial-run outcomes rather
	// than transport/validation failures.
	if result.States != nil {
		for _, name := range result.Order {
			state := result.States[name]
			if state.Status == StatusSucceeded {
				r.ledger.IngestStage(name, state.Output)
			}
		}
	}
	if err == nil || result.States != nil {
		copyResult := result
		r.last = &copyResult
	}
	return result, nil
}
