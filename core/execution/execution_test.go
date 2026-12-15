package execution

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeExecutor struct {
	reqs   []Request
	result Result
	err    error
}

func (f *fakeExecutor) Execute(_ context.Context, req Request) (Result, error) {
	f.reqs = append(f.reqs, req)
	return f.result, f.err
}

func validRequest() Request {
	return Request{TaskID: "t1", Actor: "tester", Tool: "nmap", Target: "example.local", Risk: RiskLow, Args: []string{"-sV", "example.local"}}
}

func TestScopePolicyValidationAndMatching(t *testing.T) {
	if _, err := NewScopePolicy(ScopePolicyConfig{MaxRisk: "extreme"}); err == nil {
		t.Fatal("expected invalid max risk")
	}
	p, err := NewScopePolicy(ScopePolicyConfig{AllowedTools: []string{"nmap", "httpx"}, DeniedTools: []string{"rm"}, AllowedTargets: []string{"example.*"}, DeniedTargets: []string{"*.internal"}, MaxRisk: RiskHigh, RequireApprovalAt: RiskHigh})
	if err != nil {
		t.Fatal(err)
	}
	req := validRequest()
	d, err := p.Authorize(context.Background(), req)
	if err != nil || !d.Allowed || d.Reason == "" {
		t.Fatalf("expected allow, got %+v err=%v", d, err)
	}
	req.Tool = "curl"
	if d, _ := p.Authorize(context.Background(), req); d.Allowed || d.NeedsApproval {
		t.Fatal("unlisted tool must be denied")
	}
	req = validRequest()
	req.Target = "host.internal"
	if d, _ := p.Authorize(context.Background(), req); d.Allowed {
		t.Fatal("denied target must win")
	}
	req = validRequest()
	req.Risk = RiskHigh
	if d, _ := p.Authorize(context.Background(), req); d.Allowed || !d.NeedsApproval || d.Reason != "risk high requires approval" {
		t.Fatalf("high risk should need approval, got %+v", d)
	}
	okCalled := false
	p.SetApprovalVerifier(func(context.Context, Request) (bool, error) { okCalled = true; return true, nil })
	if d, _ := p.Authorize(context.Background(), req); !d.NeedsApproval || d.Allowed {
		t.Fatalf("approval without an id must not be accepted: %+v", d)
	}
	req.ApprovalID = "apr-1"
	// An approval ID must be verified by the callback.
	if d, _ := p.Authorize(context.Background(), req); !d.Allowed || !okCalled {
		t.Fatalf("verified approval should allow: %+v called=%v", d, okCalled)
	}
	// A high-risk request still cannot exceed a lower configured ceiling.
	low, _ := NewScopePolicy(ScopePolicyConfig{MaxRisk: RiskMedium, RequireApprovalAt: RiskHigh})
	low.SetApprovalVerifier(func(context.Context, Request) (bool, error) { return true, nil })
	if d, _ := low.Authorize(context.Background(), req); d.Allowed || d.NeedsApproval {
		t.Fatalf("max risk must remain a hard ceiling: %+v", d)
	}
}

func TestGatewayRecordsRequestAndCompletionWithoutRawOutput(t *testing.T) {
	p, _ := NewScopePolicy(ScopePolicyConfig{AllowedTools: []string{"nmap"}, AllowedTargets: []string{"*.local"}})
	rec := NewMemoryRecorder()
	ex := &fakeExecutor{result: Result{Output: "secret output", ExitCode: 0}}
	g, err := NewGateway(p, ex, rec)
	if err != nil {
		t.Fatal(err)
	}
	req := validRequest()
	res, err := g.Execute(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "secret output" || len(ex.reqs) != 1 {
		t.Fatalf("execution did not run: %+v", res)
	}
	events := rec.Events()
	if len(events) != 2 || events[0].Type != "execution.requested" || events[1].Type != "execution.completed" {
		t.Fatalf("unexpected events: %+v", events)
	}
	if events[0].OutputHash != "" || events[1].OutputHash == "" || events[1].Tool != "nmap" {
		t.Fatalf("evidence hash missing or raw output leaked: %+v", events)
	}
	if strings.Contains(events[1].Error, "secret") {
		t.Fatal("raw output leaked into error")
	}
}

func TestGatewayDryRunDeniedAndRecorderFailure(t *testing.T) {
	p, _ := NewScopePolicy(ScopePolicyConfig{AllowedTools: []string{"nmap"}, AllowedTargets: []string{"example.local"}})
	rec := NewMemoryRecorder()
	ex := &fakeExecutor{result: Result{Output: "ok"}}
	g, _ := NewGateway(p, ex, rec)
	req := validRequest()
	req.DryRun = true
	res, err := g.Execute(context.Background(), req)
	if err != nil || !res.DryRun || len(ex.reqs) != 0 {
		t.Fatalf("dry run must not execute: res=%+v err=%v", res, err)
	}
	if ev := rec.Events(); len(ev) != 2 || ev[1].Type != "execution.dry_run" {
		t.Fatalf("dry-run evidence missing: %+v", ev)
	}
	req.DryRun = false
	req.Tool = "curl"
	if _, err := g.Execute(context.Background(), req); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected denied, got %v", err)
	}
	req.Tool = "nmap"
	failRec := NewMemoryRecorder()
	failRec.SetFailure(errors.New("disk full"))
	fg, _ := NewGateway(p, ex, failRec)
	if _, err := fg.Execute(context.Background(), req); err == nil || len(ex.reqs) != 0 {
		t.Fatalf("recorder failure must block execution and report error: reqs=%d err=%v", len(ex.reqs), err)
	}
}

func TestRequestValidation(t *testing.T) {
	req := Request{}
	if err := req.Validate(); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("expected invalid request, got %v", err)
	}
	if _, err := NewGateway(nil, &fakeExecutor{}, NewMemoryRecorder()); err == nil {
		t.Fatal("nil policy should fail")
	}
	if _, err := NewGateway(&ScopePolicy{}, nil, NewMemoryRecorder()); !errors.Is(err, ErrNoExecutor) {
		t.Fatalf("expected no executor, got %v", err)
	}
	req = validRequest()
	req.Timeout = -time.Second
	if err := req.Validate(); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("expected negative timeout rejection, got %v", err)
	}
	if ArgsHash([]string{"a", "b"}) == ArgsHash([]string{"ab"}) {
		t.Fatal("argv boundaries must be hashed distinctly")
	}
}
