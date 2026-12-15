package lateral

import (
	"context"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

func TestADToolManifestHas53UniqueTools(t *testing.T) {
	if len(ADTools) != 53 {
		t.Fatalf("AD tool count = %d, want 53", len(ADTools))
	}
	names := map[string]bool{}
	for _, tool := range ADTools {
		if !strings.HasPrefix(tool.Name, "ad.") {
			t.Fatalf("tool name %q lacks ad. prefix", tool.Name)
		}
		if names[tool.Name] {
			t.Fatalf("duplicate AD tool %q", tool.Name)
		}
		names[tool.Name] = true
		if tool.Description == "" || tool.Stage == "" || !tool.Risk.Valid() {
			t.Fatalf("invalid AD tool descriptor %+v", tool)
		}
	}
	if got := len(ADToolNames()); got != 53 {
		t.Fatalf("ADToolNames = %d", got)
	}
	cfg := ADToolConfig("qisha-ad-test")
	if len(cfg.Tools) != 53 {
		t.Fatalf("config tools = %d", len(cfg.Tools))
	}
}

func TestRegisterADToolsExposesMCPAndDryRuns(t *testing.T) {
	reg, err := mcpbridge.CatalogRegistry()
	if err != nil {
		t.Fatal(err)
	}
	before := len(reg.Tools())
	if err := RegisterADTools(reg, "qisha-ad-test"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if got := len(reg.Tools()); got != before+53 {
		t.Fatalf("registered tools = %d, want %d", got, before+53)
	}
	if err := RegisterADTools(reg, "qisha-ad-test"); err == nil {
		t.Fatalf("second registration should fail on duplicate names")
	}
	gw, err := execution.NewGateway(allowAllAD{}, captureADExec{}, execution.NewMemoryRecorder())
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := mcpbridge.NewBridge(reg, gw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.Call(context.Background(), mcpbridge.CallRequest{
		TaskID: "t-ad", Tool: "ad.users.enum", Target: "demo.local",
		Arguments: map[string]any{"target": "demo.local", "options": []any{"--filter", "admin"}},
		DryRun:    true,
	}); err != nil {
		t.Fatalf("dry-run AD tool: %v", err)
	}
}

type allowAllAD struct{}

func (allowAllAD) Authorize(context.Context, execution.Request) (execution.Decision, error) {
	return execution.Decision{Allowed: true}, nil
}

type captureADExec struct{}

func (captureADExec) Execute(context.Context, execution.Request) (execution.Result, error) {
	return execution.Result{ExitCode: 0, Output: "ok"}, nil
}
