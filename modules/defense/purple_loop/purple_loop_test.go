package purple_loop

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/defense"
)

type loopExecutor struct{ calls int }

func (e *loopExecutor) Execute(_ context.Context, req execution.Request) (execution.Result, error) {
	e.calls++
	return execution.Result{Output: "ok", ExitCode: 0}, nil
}

type hitDetector struct{}

func (hitDetector) Name() string { return "hit-detector" }
func (hitDetector) Detect(_ context.Context, snapshot defense.Snapshot) ([]defense.Alert, error) {
	for _, entry := range snapshot.Logs {
		if entry.Message == "hit" {
			return []defense.Alert{{Rule: "detected", Severity: defense.SeverityHigh, Message: "hit observed"}}, nil
		}
	}
	return nil, nil
}

func TestPurpleLoopScoresAttackBaselineAndDeniedCase(t *testing.T) {
	policy, err := execution.NewScopePolicy(execution.ScopePolicyConfig{
		AllowedTools: []string{"curl"}, MaxRisk: execution.RiskMedium, RequireApprovalAt: execution.RiskHigh,
	})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	recorder := execution.NewMemoryRecorder()
	exec := &loopExecutor{}
	gateway, err := execution.NewGateway(policy, exec, recorder)
	if err != nil {
		t.Fatalf("gateway: %v", err)
	}
	monitor := defense.NewMonitor(hitDetector{})
	loop, err := New(gateway, monitor)
	if err != nil {
		t.Fatalf("loop: %v", err)
	}
	baseReq := execution.Request{
		TaskID: "t1", Actor: "red", Tool: "curl", Target: "http://lab.local", Risk: execution.RiskLow,
	}
	hitCase := AttackCase{
		ID: "attack-1", Name: "probe", Request: baseReq, ExpectedRule: "detected",
		Observe: func(context.Context, execution.Result, error) defense.Snapshot {
			return defense.Snapshot{Logs: []defense.LogEntry{{Message: "hit"}}}
		},
	}
	benignCase := AttackCase{ID: "benign-1", Name: "baseline", Request: baseReq}
	deniedReq := baseReq
	deniedReq.Tool = "wget"
	deniedCase := AttackCase{ID: "denied-1", Name: "not allowed", Request: deniedReq, ExpectedRule: "detected"}

	report, err := loop.Run(context.Background(), []AttackCase{hitCase, benignCase, deniedCase})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.Total != 3 || report.Passed != 2 {
		t.Fatalf("report totals: total=%d passed=%d", report.Total, report.Passed)
	}
	if report.Score < 0.66 || report.Score > 0.67 {
		t.Fatalf("score = %v, want 2/3", report.Score)
	}
	outcomes := report.Outcomes
	if !outcomes[0].Executed || !outcomes[0].Detection || !outcomes[0].Passed {
		t.Fatalf("attack outcome: %#v", outcomes[0])
	}
	if !outcomes[1].Executed || !outcomes[1].Passed || outcomes[1].Detection == false {
		t.Fatalf("benign outcome: %#v", outcomes[1])
	}
	if outcomes[2].Executed || outcomes[2].Passed || outcomes[2].ExecutionError == "" {
		t.Fatalf("denied outcome: %#v", outcomes[2])
	}
	if exec.calls != 2 {
		t.Fatalf("executor calls = %d, want 2", exec.calls)
	}
}
