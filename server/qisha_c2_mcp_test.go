package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/c2"
	"github.com/Autumn-27/artex/core/execution"
	sessionstate "github.com/Autumn-27/artex/core/session_state"
	"github.com/Autumn-27/artex/modules/c2/c2mcp"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

type c2TestBackend struct {
	listeners []c2.ListenerSpec
	tasks     []c2.Task
	payloads  []c2.PayloadSpec
}

func (b *c2TestBackend) Name() string           { return "test" }
func (b *c2TestBackend) Capabilities() []string { return []string{"command", "listener", "payload"} }
func (b *c2TestBackend) ListSessions(context.Context) ([]c2.Session, error) {
	return nil, nil
}
func (b *c2TestBackend) CreateListener(_ context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	b.listeners = append(b.listeners, spec)
	return c2.Listener{ID: "listener-1", Name: spec.Name, Protocol: spec.Protocol, Bind: spec.Bind, Active: true}, nil
}
func (b *c2TestBackend) Task(_ context.Context, task c2.Task) (c2.TaskResult, error) {
	b.tasks = append(b.tasks, task)
	return c2.TaskResult{Output: "ok:" + task.Action, ExitCode: 0}, nil
}
func (b *c2TestBackend) BuildPayload(_ context.Context, spec c2.PayloadSpec) (c2.Payload, error) {
	b.payloads = append(b.payloads, spec)
	return c2.Payload{ID: "payload-1", Spec: spec, Ref: "test://payloads/1"}, nil
}
func (b *c2TestBackend) Close() error { return nil }

func newC2TestServer(t *testing.T) (*Server, *qishaRuntime, *c2TestBackend, http.Handler) {
	t.Helper()
	tools, _, err := loadQishaTools(t.TempDir())
	if err != nil {
		t.Fatalf("load tools: %v", err)
	}
	if err := c2mcp.Register(tools); err != nil {
		t.Fatalf("register c2 tools: %v", err)
	}
	policyCfg := execution.ScopePolicyConfig{
		AllowedTools: []string{"c2.task", "c2.listener", "c2.payload"}, MaxRisk: execution.RiskHigh, RequireApprovalAt: execution.RiskHigh,
	}
	policy, err := execution.NewScopePolicy(policyCfg)
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	policy.SetApprovalVerifier(func(context.Context, execution.Request) (bool, error) { return true, nil })
	reg := c2.NewRegistry()
	backend := &c2TestBackend{}
	if err := reg.Register(backend); err != nil {
		t.Fatalf("register backend: %v", err)
	}
	rec := execution.NewMemoryRecorder()
	gateway, err := execution.NewGateway(policy, &qishaExecutor{c2: reg}, rec)
	if err != nil {
		t.Fatalf("gateway: %v", err)
	}
	dispatcher, err := c2.NewDispatcher(reg, gateway)
	if err != nil {
		t.Fatalf("dispatcher: %v", err)
	}
	bridge, err := mcpbridge.NewBridge(tools, gateway)
	if err != nil {
		t.Fatalf("bridge: %v", err)
	}
	rt := &qishaRuntime{
		tools: tools, bridge: bridge, c2: reg, dispatcher: dispatcher, gateway: gateway,
		recorder: rec, session: sessionstate.NewStore(), policy: policyCfg,
	}
	s := &Server{qisha: rt}
	mux := http.NewServeMux()
	s.registerQishaRoutes(mux)
	return s, rt, backend, mux
}

func callQishaMCP(t *testing.T, mux http.Handler, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/qisha/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcp = %d: %s", rec.Code, rec.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	return response
}

func TestQishaMCPC2ControlLoop(t *testing.T) {
	_, rt, backend, mux := newC2TestServer(t)

	list := callQishaMCP(t, mux, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	result, _ := list["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	names := map[string]bool{}
	for _, item := range tools {
		if entry, ok := item.(map[string]any); ok {
			if name, ok := entry["name"].(string); ok {
				names[name] = true
			}
		}
	}
	for _, want := range []string{"c2.listener.create", "c2.task", "c2.payload.build"} {
		if !names[want] {
			t.Fatalf("tools/list missing %s", want)
		}
	}

	call := func(id int, name string, arguments map[string]any) map[string]any {
		params := map[string]any{"name": name, "arguments": arguments, "task_id": "task-c2", "actor": "tester", "target": "asset-1", "approval_id": "approval-1"}
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": params})
		return callQishaMCP(t, mux, string(raw))
	}

	response := call(2, "c2.listener.create", map[string]any{
		"backend": "test", "name": "listener-1", "protocol": "http", "bind": "127.0.0.1:8443",
		"options": []string{"profile=operator", "mode=test"}, "target": "asset-1",
	})
	if result, _ := response["result"].(map[string]any); result == nil || result["isError"] == true {
		t.Fatalf("listener create failed: %#v", response)
	}
	response = call(3, "c2.task", map[string]any{
		"backend": "test", "session_id": "session-1", "action": "whoami", "args": []string{"--json"}, "target": "asset-1",
	})
	if result, _ := response["result"].(map[string]any); result == nil || result["isError"] == true {
		t.Fatalf("task failed: %#v", response)
	}
	response = call(4, "c2.payload.build", map[string]any{
		"backend": "test", "payload_name": "profile-1", "os": "linux", "arch": "amd64", "format": "elf", "target": "asset-1",
	})
	if result, _ := response["result"].(map[string]any); result == nil || result["isError"] == true {
		t.Fatalf("payload build failed: %#v", response)
	}

	if len(backend.listeners) != 1 || backend.listeners[0].Config["profile"] != "operator" {
		t.Fatalf("unexpected listeners: %#v", backend.listeners)
	}
	if len(backend.tasks) != 1 || backend.tasks[0].Action != "whoami" || len(backend.tasks[0].Args) != 1 || backend.tasks[0].Args[0] != "--json" {
		t.Fatalf("unexpected tasks: %#v", backend.tasks)
	}
	if len(backend.payloads) != 1 || backend.payloads[0].Name != "profile-1" || backend.payloads[0].OS != "linux" {
		t.Fatalf("unexpected payload specs: %#v", backend.payloads)
	}
	memory, ok := rt.recorder.(*execution.MemoryRecorder)
	if !ok {
		t.Fatalf("unexpected recorder type %T", rt.recorder)
	}
	events := memory.Events()
	if len(events) != 6 {
		t.Fatalf("evidence events=%d, want 6", len(events))
	}
	wantTools := []string{"c2.listener", "c2.listener", "c2.task", "c2.task", "c2.payload", "c2.payload"}
	for i, want := range wantTools {
		if events[i].Tool != want {
			t.Fatalf("event %d tool=%q, want %q", i, events[i].Tool, want)
		}
	}
	snapshot := rt.session.Snapshot(false)
	if len(snapshot.Commands) != 3 {
		t.Fatalf("session commands = %d, want 3", len(snapshot.Commands))
	}
}
