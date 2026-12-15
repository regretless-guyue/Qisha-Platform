package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/core/execution"
)

func TestQishaRuntimeDefaultsToDirectMode(t *testing.T) {
	_, rt, _ := newTestQishaServer(t)
	if rt.policy.MaxRisk != execution.RiskCritical {
		t.Fatalf("default max risk = %q, want critical", rt.policy.MaxRisk)
	}
	if rt.policy.RequireApprovalAt != execution.RiskNone {
		t.Fatalf("default approval gate = %q, want none", rt.policy.RequireApprovalAt)
	}
}

func TestQishaRuntimePolicyFileCannotReintroduceApproval(t *testing.T) {
	dir := t.TempDir()
	policy := `{"max_risk":"critical","require_approval_at":"low","allowed_tools":["*"]}`
	if err := os.WriteFile(filepath.Join(dir, "qisha-policy.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := newQishaRuntime(dir)
	if err != nil {
		t.Fatalf("newQishaRuntime: %v", err)
	}
	if rt.policy.RequireApprovalAt != execution.RiskNone {
		t.Fatalf("policy file reintroduced approval gate: %q", rt.policy.RequireApprovalAt)
	}
	if rt.policy.MaxRisk != execution.RiskCritical {
		t.Fatalf("policy file max risk not applied: %q", rt.policy.MaxRisk)
	}
	// A high-risk dry-run through the gateway must not ask for approval.
	res, err := rt.gateway.Execute(context.Background(), execution.Request{
		TaskID: "direct-mode-test", Actor: "tester", Tool: "nmap", Target: "example.local",
		Args: []string{"--version"}, Risk: execution.RiskCritical, DryRun: true,
	})
	if err != nil || !res.DryRun {
		t.Fatalf("high-risk dry-run should pass without approval: res=%+v err=%v", res, err)
	}
	closeQishaRuntime(rt)
}

func closeQishaRuntime(rt *qishaRuntime) {
	if rt == nil {
		return
	}
	if rec, ok := rt.recorder.(*execution.FileRecorder); ok {
		_ = rec.Close()
	}
}

func TestQishaAgentToolsListedAndExecuteDryRun(t *testing.T) {
	s, rt, _ := newTestQishaServer(t)
	tools := s.qishaAgentTools()
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name())
	}
	if got := strings.Join(names, ","); got != "qisha_execute,qisha_armor,qisha_knowledge" {
		t.Fatalf("qisha agent tools = %s", got)
	}

	// Usable directly from a normal chat context, with automatic task id.
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{SessionID: "chat-session-42"})
	res, err := tools[0].Call(ctx, json.RawMessage(`{"name":"nmap_scan","arguments":{"target":"example.local"},"dry_run":true}`), nil)
	if err != nil || res.IsError {
		t.Fatalf("qisha_execute dry-run failed: res=%+v err=%v", res, err)
	}
	events, _, err := rt.readEvidence(10)
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	if len(events) < 2 {
		t.Fatalf("expected evidence for direct tool call, got %d", len(events))
	}
	if events[0].TaskID != "chat-chat-session-42" && events[0].TaskID != "chat-session-42" {
		// qishaTaskID prefixes chat- for session ids; either shape proves the
		// conversation context reached the execution gateway.
		if !strings.Contains(events[0].TaskID, "chat-session-42") {
			t.Fatalf("evidence task id = %q, want chat session context", events[0].TaskID)
		}
	}

	// Explicit task id wins.
	res, err = tools[0].Call(context.Background(), json.RawMessage(`{"name":"nmap_scan","arguments":{"target":"example.local"},"task_id":"task-explicit","dry_run":true}`), nil)
	if err != nil || res.IsError {
		t.Fatalf("explicit task dry-run failed: res=%+v err=%v", res, err)
	}
	events, _, _ = rt.readEvidence(10)
	if events[len(events)-2].TaskID != "task-explicit" {
		t.Fatalf("latest task id = %q, want task-explicit", events[len(events)-2].TaskID)
	}

	// Unknown tool should surface as an ordinary tool error, not panic.
	res, err = tools[0].Call(context.Background(), json.RawMessage(`{"name":"does_not_exist","arguments":{"target":"x"},"dry_run":true}`), nil)
	if err != nil {
		t.Fatalf("unknown tool should return tool result, got err=%v", err)
	}
	if !res.IsError {
		t.Fatalf("unknown tool should be IsError: %+v", res)
	}
}

func TestQishaKnowledgeAgentToolSharesStore(t *testing.T) {
	s, rt, _ := newTestQishaServer(t)
	tools := s.qishaAgentTools()
	knowledgeTool := tools[2]

	res, err := knowledgeTool.Call(context.Background(), json.RawMessage(`{"action":"search","q":"sql","limit":3}`), nil)
	if err != nil || res.IsError {
		t.Fatalf("knowledge search failed: res=%+v err=%v", res, err)
	}
	res, err = knowledgeTool.Call(context.Background(), json.RawMessage(`{"action":"add","title":"对话导入","category":"测试","tags":["chat"],"content":"来自聊天的知识"}`), nil)
	if err != nil || res.IsError {
		t.Fatalf("knowledge add failed: res=%+v err=%v", res, err)
	}
	if hits := rt.knowledge.Search("来自聊天", "", 5); len(hits) != 1 {
		t.Fatalf("knowledge added through tool not visible in shared store: %#v", hits)
	}
}

func TestQishaKnowledgeStatusIncludesEntries(t *testing.T) {
	_, _, mux := newTestQishaServer(t)
	req, _ := http.NewRequest(http.MethodGet, "/api/qisha/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "knowledge") {
		t.Fatalf("status missing knowledge: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"direct_mode":true`) || !strings.Contains(rec.Body.String(), `"require_approval_at":"none"`) {
		t.Fatalf("status missing direct mode: %s", rec.Body.String())
	}
}
