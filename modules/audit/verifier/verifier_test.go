package verifier

import (
	"context"
	"testing"
	"time"

	"github.com/Autumn-27/artex/core/evidence"
)

func samplePOC() POC {
	return POC{
		Ref:               "poc://cve-demo/1",
		Module:            evidence.ModuleAudit,
		Target:            "app.local",
		Action:            "exploit.replay",
		SessionID:         "s1",
		ExpectedSubstring: "PWNED",
	}
}

func TestVerifierReproducibleReplayWithControl(t *testing.T) {
	var calls []string
	executor := ExecutorFunc(func(_ context.Context, poc POC, replay int) (RunResult, error) {
		calls = append(calls, poc.Target)
		if poc.Target == "control.local" {
			return RunResult{ExitCode: 0, Output: "SAFE: no marker"}, nil
		}
		return RunResult{ExitCode: 0, Output: "PWNED uid=0"}, nil
	})
	v := New(executor)
	control := samplePOC()
	control.Target = "control.local"
	verdict := v.Verify(context.Background(), Request{POC: samplePOC(), Control: &control, HighRisk: true})
	if !verdict.Verified || !verdict.Deterministic {
		t.Fatalf("verdict = %+v", verdict)
	}
	if verdict.EvidenceLevel != evidence.LevelL3 || verdict.Status != evidence.StatusConfirmed {
		t.Fatalf("level=%s status=%s", verdict.EvidenceLevel, verdict.Status)
	}
	if verdict.Replays != 2 || len(calls) != 3 {
		t.Fatalf("replays=%d calls=%d", verdict.Replays, len(calls))
	}
	if verdict.Evidence.Module != evidence.ModuleAudit || verdict.Evidence.PocRef != "poc://cve-demo/1" ||
		verdict.Evidence.Status != evidence.StatusConfirmed || verdict.Evidence.EvidenceLevel != evidence.LevelL3 {
		t.Fatalf("evidence = %+v", verdict.Evidence)
	}
	if err := verdict.Evidence.Validate(); err != nil {
		t.Fatalf("evidence invalid: %v", err)
	}
}

func TestVerifierRejectsNonDeterministicAndMissingEvidence(t *testing.T) {
	counter := 0
	v := New(ExecutorFunc(func(context.Context, POC, int) (RunResult, error) {
		counter++
		if counter == 1 {
			return RunResult{ExitCode: 0, Output: "PWNED first"}, nil
		}
		return RunResult{ExitCode: 0, Output: "PWNED second"}, nil
	}))
	verdict := v.Verify(context.Background(), Request{POC: samplePOC()})
	if verdict.Verified || verdict.Deterministic || verdict.Status != evidence.StatusUnverified {
		t.Fatalf("non-deterministic verdict = %+v", verdict)
	}
	if verdict.EvidenceLevel != evidence.LevelL1 {
		t.Fatalf("level = %s", verdict.EvidenceLevel)
	}

	missing := samplePOC()
	missing.Ref = ""
	called := false
	v = New(ExecutorFunc(func(context.Context, POC, int) (RunResult, error) {
		called = true
		return RunResult{}, nil
	}))
	verdict = v.Verify(context.Background(), Request{POC: missing})
	if verdict.Verified || verdict.Status != evidence.StatusRejected || called {
		t.Fatalf("missing poc verdict=%+v called=%v", verdict, called)
	}
	if verdict.EvidenceLevel != evidence.LevelL1 {
		t.Fatalf("missing poc level = %s", verdict.EvidenceLevel)
	}
}

func TestVerifierTimeoutAndMismatch(t *testing.T) {
	v := &Verifier{
		Replays: 1,
		Timeout: 20 * time.Millisecond,
		Executor: ExecutorFunc(func(ctx context.Context, _ POC, _ int) (RunResult, error) {
			<-ctx.Done()
			return RunResult{}, ctx.Err()
		}),
	}
	verdict := v.Verify(context.Background(), Request{POC: samplePOC()})
	if verdict.Verified || verdict.Status != evidence.StatusTimeout {
		t.Fatalf("timeout verdict = %+v", verdict)
	}

	badExit := 7
	poc := samplePOC()
	poc.ExpectedExitCode = &badExit
	v = &Verifier{Replays: 1, Executor: ExecutorFunc(func(context.Context, POC, int) (RunResult, error) {
		return RunResult{ExitCode: 0, Output: "PWNED"}, nil
	})}
	verdict = v.Verify(context.Background(), Request{POC: poc})
	if verdict.Verified || verdict.Status != evidence.StatusUnverified {
		t.Fatalf("mismatch verdict = %+v", verdict)
	}

	verdict = (&Verifier{}).Verify(context.Background(), Request{POC: samplePOC()})
	if verdict.Verified || verdict.Status != evidence.StatusRejected {
		t.Fatalf("nil executor verdict = %+v", verdict)
	}
}
