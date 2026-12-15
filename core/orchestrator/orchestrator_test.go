package orchestrator

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestKnowledgeGraphUpsertEdgesAndIsolation(t *testing.T) {
	g := NewKnowledgeGraph()
	a, err := g.UpsertNode(KnowledgeNode{Type: "asset", Label: "a", Props: map[string]any{"k": "v"}})
	if err != nil || a.ID == "" || a.CreatedAt.IsZero() {
		t.Fatalf("bad upsert: %+v err=%v", a, err)
	}
	if _, err := g.UpsertNode(KnowledgeNode{ID: "b", Type: "asset", Label: "b"}); err != nil {
		t.Fatal(err)
	}
	e, err := g.AddEdge(KnowledgeEdge{Type: "can_reach", From: a.ID, To: "b", Props: map[string]any{"x": 1}})
	if err != nil || e.ID == "" {
		t.Fatalf("bad edge: %+v err=%v", e, err)
	}
	if _, err := g.AddEdge(KnowledgeEdge{ID: e.ID, Type: "can_reach", From: a.ID, To: "b"}); err == nil {
		t.Fatal("duplicate edge id should fail")
	}
	if _, err := g.AddEdge(KnowledgeEdge{Type: "can_reach", From: a.ID, To: "missing"}); err == nil {
		t.Fatal("unknown endpoint should fail")
	}
	if got := g.Neighbors(a.ID, "can_reach", "both"); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("unexpected neighbors: %+v", got)
	}
	if got := g.NodesByType("asset"); len(got) != 2 || got[0].ID > got[1].ID {
		t.Fatalf("nodes not sorted: %+v", got)
	}
	updated, _ := g.UpsertNode(KnowledgeNode{ID: a.ID, Type: "asset", Label: "a2"})
	if updated.CreatedAt != a.CreatedAt || updated.Label != "a2" {
		t.Fatalf("update did not preserve creation time: %+v", updated)
	}
	snap := g.Snapshot()
	for i := range snap.Nodes {
		if snap.Nodes[i].ID == a.ID {
			snap.Nodes[i].Props["k"] = "mutated"
		}
	}
	if n, _ := g.Node(a.ID); n.Props["k"] != "v" {
		t.Fatal("snapshot exposed internal map")
	}
}

func TestWorkflowFanOutFanInRetryAndApproval(t *testing.T) {
	var attempts int32
	w := &Workflow{
		ID:          "wf-1",
		MaxAttempts: 2,
		Backoff:     time.Millisecond,
		MaxParallel: 1,
		Approver: ApprovalFunc(func(_ context.Context, req ApprovalRequest) (bool, error) {
			if req.Stage != "recon" || req.WorkflowID != "wf-1" {
				t.Errorf("bad approval request: %+v", req)
			}
			return true, nil
		}),
		Stages: []Stage{
			{
				Name:            "recon",
				RequireApproval: true,
				Tasks: []Task{
					{Name: "a", Run: func(_ context.Context, in TaskInput) (map[string]any, error) {
						if in.Attempt == 1 {
							return nil, errors.New("transient")
						}
						if in.PreviousError != "transient" {
							t.Errorf("retry did not carry previous error: %+v", in)
						}
						return map[string]any{"value": 1}, nil
					}},
					{Name: "b", Run: func(_ context.Context, _ TaskInput) (map[string]any, error) {
						attempts++
						return map[string]any{"value": 2}, nil
					}},
				},
			},
			{
				Name: "next",
				Tasks: []Task{{Name: "c", Run: func(_ context.Context, in TaskInput) (map[string]any, error) {
					if in.Previous["recon"]["a"].(map[string]any)["value"] != float64(1) && in.Previous["recon"]["a"].(map[string]any)["value"] != 1 {
						t.Errorf("previous stage output missing: %+v", in.Previous)
					}
					return map[string]any{"done": true}, nil
				}}},
			},
		},
	}
	res, err := w.Run(context.Background())
	if err != nil || res.Status != "succeeded" {
		t.Fatalf("workflow failed: %+v err=%v", res, err)
	}
	if len(res.Stages) != 2 || res.Stages[0].Attempts["a"] != 2 || res.Stages[1].Status != "succeeded" {
		t.Fatalf("unexpected stage results: %+v", res.Stages)
	}
	if atomic.LoadInt32(&attempts) != 1 {
		t.Fatalf("parallel task ran %d times", attempts)
	}
}

func TestWorkflowApprovalDeniedAndValidation(t *testing.T) {
	if err := (&Workflow{}).Validate(); !errors.Is(err, ErrWorkflowInvalid) {
		t.Fatalf("empty workflow should be invalid: %v", err)
	}
	w := &Workflow{ID: "wf", Stages: []Stage{{Name: "s", RequireApproval: true, Tasks: []Task{{Name: "t", Run: func(context.Context, TaskInput) (map[string]any, error) { return nil, nil }}}}}}
	res, err := w.Run(context.Background())
	if !errors.Is(err, ErrApprovalUnavailable) || res.Status != "denied" {
		t.Fatalf("expected approval unavailable, got res=%+v err=%v", res, err)
	}
	w.Approver = ApprovalFunc(func(context.Context, ApprovalRequest) (bool, error) { return false, nil })
	res, err = w.Run(context.Background())
	if !errors.Is(err, ErrApprovalDenied) || res.Status != "denied" {
		t.Fatalf("expected approval denied, got res=%+v err=%v", res, err)
	}
}

type testAgent struct {
	id      string
	handler func(ctx context.Context, msg AgentMessage) (AgentMessage, error)
}

func (a *testAgent) Descriptor() AgentDescriptor {
	return AgentDescriptor{ID: a.id, Roles: []string{"recon"}}
}
func (a *testAgent) Handle(ctx context.Context, msg AgentMessage) (AgentMessage, error) {
	return a.handler(ctx, msg)
}

func TestCoordinatorAndToolchainRegistry(t *testing.T) {
	c := NewAgentCoordinator()
	reg := func(id string) error {
		return c.Register(&testAgent{id: id, handler: func(_ context.Context, msg AgentMessage) (AgentMessage, error) {
			return AgentMessage{From: id, Kind: "reply", Payload: map[string]any{"seen": msg.Kind}}, nil
		}})
	}
	if err := reg("a"); err != nil {
		t.Fatal(err)
	}
	if err := reg("b"); err != nil {
		t.Fatal(err)
	}
	if err := c.Register(nil); err == nil {
		t.Fatal("nil agent should fail")
	}
	if err := reg("a"); err == nil {
		t.Fatal("duplicate agent should fail")
	}
	reply, err := c.Send(context.Background(), AgentMessage{From: "operator", To: "b", Kind: "ping"})
	if err != nil || reply.From != "b" || reply.To != "operator" || reply.Kind != "reply" {
		t.Fatalf("bad reply: %+v err=%v", reply, err)
	}
	replies, errs := c.Broadcast(context.Background(), AgentMessage{From: "operator", Kind: "hi"})
	if len(replies) != 2 || len(errs) != 0 {
		t.Fatalf("bad broadcast: replies=%d errs=%v", len(replies), errs)
	}
	if len(c.History()) != 6 {
		t.Fatalf("unexpected history size: %d", len(c.History()))
	}
	if _, err := c.Send(context.Background(), AgentMessage{To: "missing"}); err == nil {
		t.Fatal("unknown agent should fail")
	}

	tr := NewToolchainRegistry()
	if _, err := GetToolchain(tr, "x"); err == nil {
		t.Fatal("unknown tool should fail")
	}
	if err := tr.Register(Toolchain{ID: "nmap", Stage: "recon", Capabilities: []string{"scan", "tcp"}}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Register(Toolchain{ID: "nmap"}); err == nil {
		t.Fatal("duplicate tool should fail")
	}
	if err := tr.Register(Toolchain{ID: "httpx", Stage: "recon", Capabilities: []string{"probe"}}); err != nil {
		t.Fatal(err)
	}
	if got := tr.ByStage("recon"); len(got) != 2 {
		t.Fatalf("by stage = %d", len(got))
	}
	if got := tr.ByCapability("scan", "tcp"); len(got) != 1 || got[0].ID != "nmap" {
		t.Fatalf("by capability = %+v", got)
	}
}

func GetToolchain(tr *ToolchainRegistry, id string) (Toolchain, error) {
	tool, ok := tr.Get(id)
	if !ok {
		return tool, errors.New("not found")
	}
	return tool, nil
}
