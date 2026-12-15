package c2

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
)

type fakeC2Backend struct {
	sessions  []Session
	tasks     []Task
	listeners []ListenerSpec
}

type payloadBackend struct {
	fakeC2Backend
}

func (p *payloadBackend) BuildPayload(_ context.Context, spec PayloadSpec) (Payload, error) {
	return Payload{ID: "p1", Spec: spec, Ref: "backend://payload/p1"}, nil
}

func (f *fakeC2Backend) Name() string           { return "fake" }
func (f *fakeC2Backend) Capabilities() []string { return []string{"command"} }
func (f *fakeC2Backend) ListSessions(context.Context) ([]Session, error) {
	return f.sessions, nil
}
func (f *fakeC2Backend) CreateListener(_ context.Context, spec ListenerSpec) (Listener, error) {
	f.listeners = append(f.listeners, spec)
	return Listener{ID: "l1", Name: spec.Name, Protocol: spec.Protocol, Bind: spec.Bind, Active: true}, nil
}
func (f *fakeC2Backend) Task(_ context.Context, task Task) (TaskResult, error) {
	f.tasks = append(f.tasks, task)
	return TaskResult{Output: "ok:" + task.Action, ExitCode: 0}, nil
}
func (f *fakeC2Backend) Close() error { return nil }

func dispatchPolicy(t *testing.T) *execution.ScopePolicy {
	t.Helper()
	policy, err := execution.NewScopePolicy(execution.ScopePolicyConfig{
		AllowedTools: []string{"c2.task", "c2.listener", "c2.payload"}, MaxRisk: execution.RiskMedium, RequireApprovalAt: execution.RiskHigh,
	})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	return policy
}

func TestDispatcherRoutesTaskThroughGatewayAndRecordsEvidence(t *testing.T) {
	reg := NewRegistry()
	backend := &fakeC2Backend{}
	if err := reg.Register(backend); err != nil {
		t.Fatalf("register: %v", err)
	}
	rec := execution.NewMemoryRecorder()
	dispatcher, err := NewDispatcherWithExecution(reg, dispatchPolicy(t), rec)
	if err != nil {
		t.Fatalf("dispatcher: %v", err)
	}
	result, err := dispatcher.Submit(context.Background(), SubmitRequest{
		Backend: "fake", SessionID: "s1", Action: "whoami", TaskID: "task-1",
		Actor: "tester", Target: "host-1", Risk: execution.RiskLow,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if result.Output != "ok:whoami" {
		t.Fatalf("output = %q", result.Output)
	}
	if len(backend.tasks) != 1 || backend.tasks[0].SessionID != "s1" || backend.tasks[0].Action != "whoami" {
		t.Fatalf("unexpected backend task: %#v", backend.tasks)
	}
	events := rec.Events()
	if len(events) != 2 {
		t.Fatalf("evidence events = %d, want 2", len(events))
	}
	if events[0].Type != "execution.requested" || events[0].Tool != "c2.task" || events[1].Type != "execution.completed" {
		t.Fatalf("unexpected evidence: %#v", events)
	}
	if events[1].OutputHash == "" {
		t.Fatalf("completion evidence missing output hash")
	}
}

func TestDispatcherDryRunNeverCallsBackend(t *testing.T) {
	reg := NewRegistry()
	backend := &fakeC2Backend{}
	if err := reg.Register(backend); err != nil {
		t.Fatalf("register: %v", err)
	}
	rec := execution.NewMemoryRecorder()
	dispatcher, _ := NewDispatcherWithExecution(reg, dispatchPolicy(t), rec)
	_, err := dispatcher.Submit(context.Background(), SubmitRequest{
		Backend: "fake", SessionID: "s1", Action: "whoami", TaskID: "task-2",
		Actor: "tester", Target: "host-1", Risk: execution.RiskLow, DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if len(backend.tasks) != 0 {
		t.Fatalf("dry-run executed backend: %#v", backend.tasks)
	}
	events := rec.Events()
	if len(events) != 2 || events[1].Type != "execution.dry_run" || !events[1].DryRun {
		t.Fatalf("unexpected dry-run evidence: %#v", events)
	}
}

func TestDispatcherDeniesUnknownBackendAndUnlistedTool(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&fakeC2Backend{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	dispatcher, _ := NewDispatcherWithExecution(reg, dispatchPolicy(t), execution.NewMemoryRecorder())
	_, err := dispatcher.Submit(context.Background(), SubmitRequest{
		Backend: "missing", SessionID: "s1", Action: "x", TaskID: "t", Actor: "a", Target: "target", Risk: execution.RiskLow,
	})
	if err == nil {
		t.Fatalf("unknown backend should fail")
	}
	deny := execution.NewMemoryRecorder()
	policy, _ := execution.NewScopePolicy(execution.ScopePolicyConfig{AllowedTools: []string{"nmap"}, MaxRisk: execution.RiskMedium})
	dispatcher, _ = NewDispatcherWithExecution(reg, policy, deny)
	_, err = dispatcher.Submit(context.Background(), SubmitRequest{
		Backend: "fake", SessionID: "s1", Action: "x", TaskID: "t", Actor: "a", Target: "target", Risk: execution.RiskLow,
	})
	if err == nil {
		t.Fatalf("policy must deny c2.task not on allow list")
	}
	if len(deny.Events()) != 1 || deny.Events()[0].Type != "execution.requested" {
		t.Fatalf("denied request should be evidenced once: %#v", deny.Events())
	}
}

func TestDispatcherListenerAndPayloadUseGateway(t *testing.T) {
	reg := NewRegistry()
	backend := &payloadBackend{}
	if err := reg.Register(backend); err != nil {
		t.Fatalf("register: %v", err)
	}
	rec := execution.NewMemoryRecorder()
	dispatcher, err := NewDispatcherWithExecution(reg, dispatchPolicy(t), rec)
	if err != nil {
		t.Fatalf("dispatcher: %v", err)
	}
	listener, err := dispatcher.CreateListener(context.Background(), ListenerRequest{
		Backend: "fake", Name: "listener-1", Protocol: "http", Bind: "127.0.0.1:8443",
		Config: map[string]string{"profile": "operator"}, TaskID: "task-l", Actor: "tester",
		Target: "listener-target", Risk: execution.RiskLow,
	})
	if err != nil {
		t.Fatalf("create listener: %v", err)
	}
	if listener.ID != "l1" || listener.Protocol != "http" || !listener.Active {
		t.Fatalf("unexpected listener: %#v", listener)
	}
	if len(backend.listeners) != 1 || backend.listeners[0].Name != "listener-1" || backend.listeners[0].Config["profile"] != "operator" {
		t.Fatalf("unexpected listener spec: %#v", backend.listeners)
	}
	payload, err := dispatcher.BuildPayload(context.Background(), PayloadRequest{
		Backend: "fake", Spec: PayloadSpec{Name: "profile-1", OS: "linux", Arch: "amd64", Format: "elf", Options: map[string]string{"profile": "operator"}},
		TaskID: "task-p", Actor: "tester", Target: "payload-target", Risk: execution.RiskLow,
	})
	if err != nil {
		t.Fatalf("build payload: %v", err)
	}
	if payload.ID != "p1" || payload.Spec.Name != "profile-1" || payload.Ref != "backend://payload/p1" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	events := rec.Events()
	if len(events) != 4 {
		t.Fatalf("evidence events = %d, want 4", len(events))
	}
	if events[0].Tool != "c2.listener" || events[1].Type != "execution.completed" || events[2].Tool != "c2.payload" || events[3].Type != "execution.completed" {
		t.Fatalf("unexpected control evidence: %#v", events)
	}
}

func TestDispatcherPayloadRejectsBackendWithoutBuilder(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&fakeC2Backend{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	dispatcher, err := NewDispatcherWithExecution(reg, dispatchPolicy(t), execution.NewMemoryRecorder())
	if err != nil {
		t.Fatalf("dispatcher: %v", err)
	}
	if _, err := dispatcher.BuildPayload(context.Background(), PayloadRequest{
		Backend: "fake", Spec: PayloadSpec{Name: "profile-1"}, TaskID: "task-p", Actor: "tester", Target: "target", Risk: execution.RiskLow,
	}); err == nil {
		t.Fatalf("backend without PayloadBuilder should fail")
	}
}
