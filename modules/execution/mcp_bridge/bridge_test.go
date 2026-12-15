package mcpbridge

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
)

type captureExecutor struct {
	requests []execution.Request
}

func (c *captureExecutor) Execute(_ context.Context, req execution.Request) (execution.Result, error) {
	c.requests = append(c.requests, req)
	return execution.Result{Output: "captured", ExitCode: 0}, nil
}

func bridgePolicy(t *testing.T, allowed ...string) *execution.ScopePolicy {
	t.Helper()
	policy, err := execution.NewScopePolicy(execution.ScopePolicyConfig{
		AllowedTools: allowed, MaxRisk: execution.RiskMedium, RequireApprovalAt: execution.RiskHigh,
	})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	return policy
}

func TestBridgeExpandsSchemaDefaultsAndRecordsEvidence(t *testing.T) {
	reg, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	rec := execution.NewMemoryRecorder()
	exec := &captureExecutor{}
	gateway, err := execution.NewGateway(bridgePolicy(t, "nmap"), exec, rec)
	if err != nil {
		t.Fatalf("gateway: %v", err)
	}
	bridge, err := NewBridge(reg, gateway)
	if err != nil {
		t.Fatalf("bridge: %v", err)
	}
	result, err := bridge.Call(context.Background(), CallRequest{
		TaskID: "task-1", Actor: "tester", Tool: "nmap_scan", Target: "example.local", Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if result.Output != "captured" {
		t.Fatalf("output = %q", result.Output)
	}
	if len(exec.requests) != 1 {
		t.Fatalf("executor calls = %d", len(exec.requests))
	}
	req := exec.requests[0]
	if req.Tool != "nmap" || req.Target != "example.local" || req.Risk != execution.RiskLow {
		t.Fatalf("unexpected execution request: %#v", req)
	}
	wantArgs := []string{"-sV", "-p", "1-1000", "example.local"}
	if len(req.Args) != len(wantArgs) {
		t.Fatalf("args = %#v, want %#v", req.Args, wantArgs)
	}
	for i := range wantArgs {
		if req.Args[i] != wantArgs[i] {
			t.Fatalf("args = %#v, want %#v", req.Args, wantArgs)
		}
	}
	if req.Metadata["mcp_tool"] != "nmap_scan" {
		t.Fatalf("missing mcp_tool metadata: %#v", req.Metadata)
	}
	if len(rec.Events()) != 2 {
		t.Fatalf("evidence events = %d", len(rec.Events()))
	}
}

func TestBridgeFailsClosedOnPolicyAndSchemaErrors(t *testing.T) {
	reg, _ := DefaultRegistry()
	rec := execution.NewMemoryRecorder()
	exec := &captureExecutor{}
	gateway, _ := execution.NewGateway(bridgePolicy(t, "nuclei"), exec, rec)
	bridge, _ := NewBridge(reg, gateway)
	_, err := bridge.Call(context.Background(), CallRequest{
		TaskID: "task-1", Tool: "nmap_scan", Target: "example.local",
	})
	if err == nil {
		t.Fatalf("unlisted executable should be denied")
	}
	if len(exec.requests) != 0 {
		t.Fatalf("denied tool reached executor")
	}
	if events := rec.Events(); len(events) != 1 || events[0].Type != "execution.requested" {
		t.Fatalf("denied call should be evidenced: %#v", events)
	}
	// A high-risk tool is above the low/medium policy ceiling and is refused
	// before reaching the executor.
	_, err = bridge.Call(context.Background(), CallRequest{
		TaskID: "task-1", Tool: "sqlmap_scan", Target: "https://example.local/?id=1",
		Arguments: map[string]any{"url": "https://example.local/?id=1"},
	})
	if err == nil {
		t.Fatalf("high-risk tool should be denied by default policy")
	}
	if len(exec.requests) != 0 {
		t.Fatalf("denied high-risk tool reached executor")
	}
}

func TestRPCToolsListAndTaskIDRequirement(t *testing.T) {
	reg, _ := DefaultRegistry()
	gateway, _ := execution.NewGateway(bridgePolicy(t, "nmap"), &captureExecutor{}, execution.NewMemoryRecorder())
	bridge, _ := NewBridge(reg, gateway)
	reply := bridge.HandleRPC(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if len(reply) == 0 {
		t.Fatalf("empty tools/list reply")
	}
	reply = bridge.HandleRPC(context.Background(), []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"nmap_scan","arguments":{"target":"example.local"}}}`))
	if len(reply) == 0 || !contains(string(reply), "task_id is required") {
		t.Fatalf("tools/call without task_id should fail: %s", reply)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
