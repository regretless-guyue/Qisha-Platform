package longhorizon

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/evidence"
)

func task(id string, deps []string, commands ...Command) TaskNode {
	return TaskNode{ID: id, Title: id, Dependencies: deps, Commands: commands, MaxAttempts: len(commands)}
}

func low(name string) Command {
	return Command{ID: name, Name: name, Target: "app.local", Risk: RiskLow, KnowledgeRef: "kb:" + name}
}

func TestGraphReadyBacktrackAndValidation(t *testing.T) {
	g := NewGraph()
	err := g.ApplyDefinitions([]TaskNode{
		task("a", nil, low("probe")),
		task("b", []string{"a"}, low("exploit")),
		task("c", []string{"b"}, low("report")),
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	ready := g.Ready()
	if len(ready) != 1 || ready[0].ID != "a" {
		t.Fatalf("ready = %+v", ready)
	}
	if err := g.SetStatus("a", StatusCompleted); err != nil {
		t.Fatal(err)
	}
	if err := g.SetStatus("b", StatusFailed); err != nil {
		t.Fatal(err)
	}
	ids, err := g.Backtrack("b")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "b,c" {
		t.Fatalf("backtrack ids = %v", ids)
	}
	if b, _ := g.Task("b"); b.Status != StatusReady {
		t.Fatalf("b status = %s", b.Status)
	}
	if c, _ := g.Task("c"); c.Status != StatusBlocked {
		t.Fatalf("c status = %s", c.Status)
	}
	cycle := NewGraph()
	if err := cycle.ApplyDefinitions([]TaskNode{task("x", []string{"y"}), task("y", []string{"x"})}); err == nil {
		t.Fatal("expected cycle rejection")
	}
	if !errors.Is(cycle.ApplyDefinitions([]TaskNode{task("x", []string{"y"}), task("y", []string{"x"})}), ErrInvalidGraph) {
		t.Fatal("expected ErrInvalidGraph")
	}
}

func TestMemoryCompressionAndRelevance(t *testing.T) {
	m := NewMemory(2)
	m.SetCharLimit(120)
	m.Add(Finding{ID: "f1", Content: "SQL injection on login form", Relevance: 0.9})
	m.Add(Finding{ID: "f2", Content: "Linux kernel version 5.10", Relevance: 0.2})
	m.Add(Finding{ID: "f3", Content: "credentials leaked in logs", Relevance: 0.7})
	m.Add(Finding{ID: "f3", Content: "credentials leaked in logs", Relevance: 0.8, Tags: []string{"creds"}})
	all := m.Compress()
	if len(all) != 2 {
		t.Fatalf("findings = %d, want 2", len(all))
	}
	if all[0].ID != "f1" || all[1].ID != "f3" || all[1].Relevance != 0.8 {
		t.Fatalf("compressed = %+v", all)
	}
	if len(all[1].Tags) != 1 || all[1].Tags[0] != "creds" {
		t.Fatalf("tags merged = %v", all[1].Tags)
	}
	top := m.Relevant("sql login", 1)
	if len(top) != 1 || top[0].ID != "f1" {
		t.Fatalf("relevant = %+v", top)
	}
}

type testPlanner struct {
	tasks  []TaskNode
	called int
	input  PlanInput
}

func (p *testPlanner) Plan(_ context.Context, input PlanInput) ([]TaskNode, error) {
	p.called++
	p.input = input
	return p.tasks, nil
}

type testSummarizer struct{}

func (testSummarizer) Summarize(_ context.Context, input SummaryInput) ([]Finding, error) {
	return input.Outcome.Findings, nil
}

type testValidator struct {
	preflightCalls int
	verifyCalls    int
	deny           bool
	verified       bool
}

func (v *testValidator) Preflight(_ context.Context, action Action) (ValidationResult, error) {
	v.preflightCalls++
	if v.deny {
		return ValidationResult{Allowed: false, Reason: "scope mismatch"}, nil
	}
	return ValidationResult{Allowed: true}, nil
}

func (v *testValidator) Verify(_ context.Context, _ TaskNode, _ Command, _ TaskOutcome) (ValidationResult, error) {
	v.verifyCalls++
	if v.verified {
		return ValidationResult{Allowed: true, Verified: true}, nil
	}
	return ValidationResult{Allowed: true, Verified: false, Reason: "proof not reproduced"}, nil
}

func TestControllerPSVEvidenceAndCheckpoints(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileCheckpointStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	planner := &testPlanner{tasks: []TaskNode{
		task("recon", nil, low("recon.scan")),
		task("verify", []string{"recon"}, low("replay.exploit")),
	}}
	validator := &testValidator{verified: true}
	c := NewController(NewGraph(), NewMemory(8),
		WithPlanner(planner),
		WithSummarizer(testSummarizer{}),
		WithValidator(validator),
		WithCheckpointStore(store),
	)
	ctx := context.Background()
	if err := c.Plan(ctx, PlanInput{Goal: "assess app", Target: "app.local", SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if planner.called != 1 || len(planner.input.Existing) != 0 {
		t.Fatalf("planner input = %+v", planner.input)
	}
	var actions []Action
	runner := RunnerFunc(func(_ context.Context, action Action) (TaskOutcome, error) {
		actions = append(actions, action)
		return TaskOutcome{
			Success: true,
			Findings: []Finding{{
				ID: "finding-" + action.TaskID, Content: "high risk finding on " + action.TaskID,
				Relevance: 0.9, Risk: RiskHigh, Status: "confirmed", PocRef: "poc://demo",
			}},
		}, nil
	})
	summary, err := c.Run(ctx, runner)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.State != StateCompleted || summary.TasksCompleted != 2 || summary.Attempts != 2 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(actions) != 2 || actions[0].TaskID != "recon" || actions[1].TaskID != "verify" {
		t.Fatalf("actions = %+v", actions)
	}
	if validator.preflightCalls != 2 || validator.verifyCalls != 2 {
		t.Fatalf("validator calls pre=%d verify=%d", validator.preflightCalls, validator.verifyCalls)
	}
	findings := c.Memory().All()
	if len(findings) != 2 {
		t.Fatalf("findings = %+v", findings)
	}
	for _, f := range findings {
		if f.EvidenceLevel == "" || f.Status != evidence.StatusConfirmed || f.PocRef == "" {
			t.Fatalf("finding not normalized: %+v", f)
		}
	}
	checkpoints := c.Checkpoints()
	if len(checkpoints) < 5 {
		t.Fatalf("checkpoints = %d", len(checkpoints))
	}
	if checkpoints[0].Label != "after-plan" {
		t.Fatalf("first checkpoint = %+v", checkpoints[0])
	}

	// Persistence: a fresh controller loads the same checkpoints and restores
	// the after-plan snapshot through Rollback.
	reloaded := NewController(NewGraph(), NewMemory(0), WithCheckpointStore(store))
	loaded := reloaded.Checkpoints()
	if len(loaded) != len(checkpoints) {
		t.Fatalf("reloaded checkpoints = %d, want %d", len(loaded), len(checkpoints))
	}
	if err := reloaded.Rollback(checkpoints[0].ID); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if reloaded.State() != StateIdle {
		t.Fatalf("reloaded state = %s, want idle", reloaded.State())
	}
	if len(reloaded.Graph().Tasks()) != 2 {
		t.Fatalf("reloaded tasks = %d", len(reloaded.Graph().Tasks()))
	}
	if len(reloaded.Checkpoints()) != 2 {
		t.Fatalf("reloaded checkpoints after rollback = %+v", reloaded.Checkpoints())
	}
	if reloaded.Checkpoints()[1].RolledBack != checkpoints[0].ID {
		t.Fatalf("rollback checkpoint = %+v", reloaded.Checkpoints()[1])
	}
}

func TestControllerPauseResumeAbort(t *testing.T) {
	planner := &testPlanner{tasks: []TaskNode{
		task("a", nil, low("probe")),
		task("b", []string{"a"}, low("exploit")),
	}}
	c := NewController(NewGraph(), NewMemory(0), WithPlanner(planner))
	if err := c.Plan(context.Background(), PlanInput{Goal: "g", Target: "t", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	runner := RunnerFunc(func(_ context.Context, action Action) (TaskOutcome, error) {
		if action.TaskID == "a" {
			if err := c.Pause(); err != nil {
				t.Errorf("pause: %v", err)
			}
		}
		return TaskOutcome{Success: true}, nil
	})
	summary, err := c.Run(context.Background(), runner)
	if err != nil {
		t.Fatalf("paused run: %v", err)
	}
	if summary.State != StatePaused || summary.TasksCompleted != 1 {
		t.Fatalf("paused summary = %+v", summary)
	}
	if _, err := c.Run(context.Background(), runner); err == nil {
		t.Fatal("run while paused should fail")
	}
	if err := c.Resume(); err != nil {
		t.Fatal(err)
	}
	summary, err = c.Run(context.Background(), runner)
	if err != nil || summary.State != StateCompleted || summary.TasksCompleted != 1 {
		t.Fatalf("resumed summary = %+v err=%v", summary, err)
	}

	// Abort cancels the active runner context and returns ErrAborted.
	abortPlanner := &testPlanner{tasks: []TaskNode{task("slow", nil, low("probe"))}}
	ca := NewController(NewGraph(), NewMemory(0), WithPlanner(abortPlanner))
	if err := ca.Plan(context.Background(), PlanInput{Goal: "g", Target: "t", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := ca.Start(); err != nil {
		t.Fatal(err)
	}
	cancelRunner := RunnerFunc(func(ctx context.Context, _ Action) (TaskOutcome, error) {
		_ = ca.Abort()
		<-ctx.Done()
		return TaskOutcome{Success: false}, ctx.Err()
	})
	summary, err = ca.Run(context.Background(), cancelRunner)
	if !errors.Is(err, ErrAborted) || summary.State != StateAborted {
		t.Fatalf("abort summary=%+v err=%v", summary, err)
	}
	slow, _ := ca.Graph().Task("slow")
	if slow.Status != StatusReady || slow.LastError == "" {
		t.Fatalf("interrupted task = %+v", slow)
	}
}

func TestControllerRetriesAlternativesAndRejectsRisk(t *testing.T) {
	planner := &testPlanner{tasks: []TaskNode{
		{ID: "retry", Title: "retry", Commands: []Command{
			{ID: "first", Name: "first", Target: "t", Risk: RiskLow},
			{ID: "second", Name: "second", Target: "t", Risk: RiskLow},
		}},
	}}
	c := NewController(NewGraph(), NewMemory(0), WithPlanner(planner))
	if err := c.Plan(context.Background(), PlanInput{Goal: "g", Target: "t", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	var seen []string
	runner := RunnerFunc(func(_ context.Context, action Action) (TaskOutcome, error) {
		seen = append(seen, action.Command.ID)
		if action.Attempt == 1 {
			return TaskOutcome{Success: false, Error: "first failed"}, nil
		}
		return TaskOutcome{Success: true}, nil
	})
	summary, err := c.Run(context.Background(), runner)
	if err != nil || summary.State != StateCompleted || summary.Attempts != 2 {
		t.Fatalf("retry summary=%+v err=%v", summary, err)
	}
	if strings.Join(seen, ",") != "first,second" {
		t.Fatalf("seen commands = %v", seen)
	}

	critical := NewController(NewGraph(), NewMemory(0))
	if err := critical.Graph().ApplyDefinitions([]TaskNode{task("danger", nil, Command{ID: "crit", Name: "crit", Target: "t", Risk: RiskCritical})}); err != nil {
		t.Fatal(err)
	}
	if err := critical.Start(); err != nil {
		t.Fatal(err)
	}
	called := false
	_, err = critical.Run(context.Background(), RunnerFunc(func(context.Context, Action) (TaskOutcome, error) {
		called = true
		return TaskOutcome{Success: true}, nil
	}))
	if err == nil || called || !strings.Contains(err.Error(), "exceeds policy ceiling") {
		t.Fatalf("critical run err=%v called=%v", err, called)
	}
}
