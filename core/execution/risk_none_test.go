package execution

import (
	"context"
	"errors"
	"testing"
)

func TestRiskNoneDisablesApprovalGateButKeepsCeilingAndAllowLists(t *testing.T) {
	if rank, ok := RiskNone.Rank(); !ok || rank != 0 {
		t.Fatalf("RiskNone rank = %d, ok = %v; want 0, true", rank, ok)
	}
	p, err := NewScopePolicy(ScopePolicyConfig{
		AllowedTools:      []string{"nmap"},
		AllowedTargets:    []string{"example.local"},
		MaxRisk:           RiskCritical,
		RequireApprovalAt: RiskNone,
	})
	if err != nil {
		t.Fatalf("NewScopePolicy: %v", err)
	}
	req := validRequest()
	req.Risk = RiskCritical
	if d, err := p.Authorize(context.Background(), req); err != nil || !d.Allowed || d.NeedsApproval {
		t.Fatalf("critical request should pass without approval: %+v err=%v", d, err)
	}

	req.ApprovalID = ""
	req.Tool = "curl"
	if d, _ := p.Authorize(context.Background(), req); d.Allowed || d.NeedsApproval {
		t.Fatalf("unlisted tool must still be denied: %+v", d)
	}

	low, err := NewScopePolicy(ScopePolicyConfig{
		AllowedTools:      []string{"nmap"},
		AllowedTargets:    []string{"example.local"},
		MaxRisk:           RiskMedium,
		RequireApprovalAt: RiskNone,
	})
	if err != nil {
		t.Fatalf("NewScopePolicy(low): %v", err)
	}
	req = validRequest()
	req.Risk = RiskCritical
	if d, _ := low.Authorize(context.Background(), req); d.Allowed || d.NeedsApproval {
		t.Fatalf("max_risk must stay a hard ceiling even without approval: %+v", d)
	}
}

func TestGatewayAllowsCriticalRequestWhenApprovalDisabled(t *testing.T) {
	p, err := NewScopePolicy(ScopePolicyConfig{
		AllowedTools:      []string{"nmap"},
		AllowedTargets:    []string{"example.local"},
		MaxRisk:           RiskCritical,
		RequireApprovalAt: RiskNone,
	})
	if err != nil {
		t.Fatal(err)
	}
	ex := &fakeExecutor{result: Result{Output: "ok"}}
	g, err := NewGateway(p, ex, NewMemoryRecorder())
	if err != nil {
		t.Fatal(err)
	}
	req := validRequest()
	req.Risk = RiskCritical
	if _, err := g.Execute(context.Background(), req); err != nil {
		t.Fatalf("critical execution should not be gated: %v", err)
	}
	if len(ex.reqs) != 1 {
		t.Fatalf("executor called %d times, want 1", len(ex.reqs))
	}

	req.Target = "other.local"
	if _, err := g.Execute(context.Background(), req); !errors.Is(err, ErrDenied) {
		t.Fatalf("target allowlist should still deny, got %v", err)
	}
}
