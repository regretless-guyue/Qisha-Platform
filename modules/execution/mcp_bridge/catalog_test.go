package mcpbridge

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
)

func TestCatalogHasAtLeast150UniqueValidTools(t *testing.T) {
	if got := CatalogSize(); got < 150 {
		t.Fatalf("catalog size = %d, want at least 150", got)
	}
	reg, err := CatalogRegistry()
	if err != nil {
		t.Fatalf("catalog registry: %v", err)
	}
	tools := reg.Tools()
	if len(tools) < 150 {
		t.Fatalf("registered tools = %d", len(tools))
	}
	names := make(map[string]bool, len(tools))
	categories := make(map[string]int)
	for _, tool := range tools {
		if names[tool.Name] {
			t.Fatalf("duplicate tool %q", tool.Name)
		}
		names[tool.Name] = true
		categories[tool.Category]++
		if tool.InputSchema.Properties["target"].Type != "string" {
			t.Fatalf("tool %s has no string target schema", tool.Name)
		}
	}
	for _, category := range []string{"recon", "web", "network", "ad", "c2", "cloud", "osint", "forensics", "reverse", "c2"} {
		if categories[category] == 0 {
			t.Fatalf("category %s missing", category)
		}
	}
}

func TestCatalogCallUsesGatewayAndNoShell(t *testing.T) {
	reg, err := CatalogRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rec := execution.NewMemoryRecorder()
	gw, err := execution.NewGateway(allowAllPolicy{}, &captureExec{}, rec)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := NewBridge(reg, gw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = bridge.Call(context.Background(), CallRequest{
		TaskID: "t1", Tool: "nmap_scan", Target: "127.0.0.1",
		Arguments: map[string]any{"target": "127.0.0.1", "options": []any{"-T2"}},
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("dry-run call: %v", err)
	}
	events := rec.Events()
	if len(events) != 2 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Tool != "nmap" {
		t.Fatalf("executable = %q", events[0].Tool)
	}
}

type allowAllPolicy struct{}

func (allowAllPolicy) Authorize(context.Context, execution.Request) (execution.Decision, error) {
	return execution.Decision{Allowed: true}, nil
}

type captureExec struct{}

func (captureExec) Execute(context.Context, execution.Request) (execution.Result, error) {
	return execution.Result{ExitCode: 0, Output: "ok"}, nil
}
