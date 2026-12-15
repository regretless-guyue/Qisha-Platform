package pipeline

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRecon17StageShape(t *testing.T) {
	if len(Recon17Stages) != 17 {
		t.Fatalf("stage count = %d, want 17", len(Recon17Stages))
	}
	p := BuildReconPipeline(nil, nil, 4)
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	seen := make(map[string]bool)
	for _, stage := range p.Stages {
		seen[stage.Name] = true
	}
	for _, name := range Recon17Stages {
		if !seen[name] {
			t.Fatalf("missing stage %s", name)
		}
	}
}

func TestReconRunnerAssetLedgerAndSkip(t *testing.T) {
	handlers := map[string]StageFunc{
		"scope": func(ctx context.Context, in StageInput) (map[string]any, error) {
			return map[string]any{"assets": []any{map[string]any{"kind": "domain", "value": "demo.local"}}}, nil
		},
		"subdomain_enum": func(ctx context.Context, in StageInput) (map[string]any, error) {
			return map[string]any{"assets": []string{"app.demo.local", "api.demo.local"}}, nil
		},
	}
	runner := NewReconRunner(handlers)
	res, err := runner.Run(context.Background(), map[string]any{"target": "demo.local"}, ReconOptions{MaxParallel: 4})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(res.States) != 17 {
		t.Fatalf("states = %d", len(res.States))
	}
	ledger := runner.Ledger()
	if ledger.Len() != 3 {
		t.Fatalf("ledger = %d %s", ledger.Len(), ledger.MergeEvidence())
	}
	// Ingesting the same assets again is idempotent and increments seen_count.
	ledger.IngestStage("subdomain_enum", map[string]any{"assets": []string{"app.demo.local"}})
	if ledger.Len() != 3 {
		t.Fatalf("ledger after duplicate = %d", ledger.Len())
	}
	// Skipped stages resolve as skipped, not blocked/failed.
	skip := map[string]bool{"vuln_scan": true, "graph_export": true}
	runner2 := NewReconRunner(nil)
	res, err = runner2.Run(context.Background(), nil, ReconOptions{Skip: skip, MaxParallel: 3})
	if err != nil {
		t.Fatalf("skip run: %v", err)
	}
	if res.States["vuln_scan"].Status != StatusSkipped || !res.Success {
		t.Fatalf("skip state = %+v success=%v", res.States["vuln_scan"], res.Success)
	}
}

func TestReconSoftDependencyFailureAndRerun(t *testing.T) {
	var scopeCalls int32
	handlers := map[string]StageFunc{
		"scope": func(ctx context.Context, in StageInput) (map[string]any, error) {
			atomic.AddInt32(&scopeCalls, 1)
			return map[string]any{"target": in.Values["target"]}, nil
		},
		"port_scan": func(ctx context.Context, in StageInput) (map[string]any, error) {
			return nil, errors.New("scanner unavailable")
		},
	}
	runner := NewReconRunner(handlers)
	res, err := runner.Run(context.Background(), map[string]any{"target": "t"}, ReconOptions{MaxParallel: 8})
	if err != nil {
		t.Fatalf("soft failure should not fail pipeline: %v", err)
	}
	if res.States["port_scan"].Status != StatusFailed {
		t.Fatalf("port_scan status = %v", res.States["port_scan"].Status)
	}
	if res.States["service_fingerprint"].Status != StatusBlocked {
		t.Fatalf("hard dependent status = %v", res.States["service_fingerprint"].Status)
	}
	// Rerun only scope; cached stages should not be re-executed.
	scopeBefore := atomic.LoadInt32(&scopeCalls)
	res, err = runner.Run(context.Background(), map[string]any{"target": "t"}, ReconOptions{Rerun: []string{"scope"}, MaxParallel: 8})
	if err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if atomic.LoadInt32(&scopeCalls) != scopeBefore+1 {
		t.Fatalf("scope calls = %d, want %d", atomic.LoadInt32(&scopeCalls), scopeBefore+1)
	}
	if res.States["port_scan"].Status != StatusFailed {
		t.Fatalf("rerun did not preserve port_scan failure: %v", res.States["port_scan"].Status)
	}
}

func TestAssetLedgerConcurrent(t *testing.T) {
	ledger := NewAssetLedger()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			ledger.Add(Asset{Kind: "host", Value: "h.local", Stage: "test"})
		}(i)
	}
	wg.Wait()
	if ledger.Len() != 1 {
		t.Fatalf("len = %d", ledger.Len())
	}
}
