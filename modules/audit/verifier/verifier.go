// Package verifier implements formal, reproducible exploitation verification.
//
// The verifier never spawns processes itself. Every PoC is executed through an
// injected Executor (normally a wrapper around the unified execution sandbox),
// replayed deterministically and optionally compared against a negative
// control. It emits the canonical Qisha evidence JSON record.
//
// Evidence levels produced automatically:
//   - L1: one successful replay (or a structural check only)
//   - L2: at least two identical successful replays (reproducible)
//   - L3: L2 replay plus a passing negative-control (differential) check
//   - L4: reserved for external formal proofs and never auto-upgraded
package verifier

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/core/evidence"
)

// POC describes a single reproducible proof-of-concept invocation.
type POC struct {
	Ref                string         `json:"ref"`
	Module             string         `json:"module,omitempty"`
	Target             string         `json:"target"`
	Action             string         `json:"action,omitempty"`
	SessionID          string         `json:"session_id"`
	ExpectedSubstring  string         `json:"expected_substring,omitempty"`
	ForbiddenSubstring string         `json:"forbidden_substring,omitempty"`
	ExpectedExitCode   *int           `json:"expected_exit_code,omitempty"`
	Metadata           map[string]any `json:"metadata,omitempty"`
}

// RunResult is returned by an Executor for one replay. The executor is
// responsible for applying the sandbox policy, timeouts and scope checks.
type RunResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	TimedOut bool   `json:"timed_out,omitempty"`
}

// Executor runs a POC replay. replay is zero-based and lets the sandbox tag
// each run/evidence record.
type Executor interface {
	Execute(ctx context.Context, poc POC, replay int) (RunResult, error)
}

// ExecutorFunc adapts a function to Executor.
type ExecutorFunc func(ctx context.Context, poc POC, replay int) (RunResult, error)

// Execute calls f.
func (f ExecutorFunc) Execute(ctx context.Context, poc POC, replay int) (RunResult, error) {
	if f == nil {
		return RunResult{}, errors.New("verifier: nil executor")
	}
	return f(ctx, poc, replay)
}

// Request bundles the primary POC and an optional negative control.
type Request struct {
	POC      POC
	Control  *POC
	HighRisk bool
}

// Check records the outcome of one verification check.
type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// Verdict is the result of Verify, including the emitted evidence record.
type Verdict struct {
	Verified      bool            `json:"verified"`
	Deterministic bool            `json:"deterministic"`
	Status        string          `json:"status"`
	EvidenceLevel string          `json:"evidence_level"`
	PocRef        string          `json:"poc_ref"`
	Replays       int             `json:"replays"`
	Checks        []Check         `json:"checks,omitempty"`
	Evidence      evidence.Record `json:"evidence"`
	Reason        string          `json:"reason,omitempty"`
}

// DefaultReplays is the number of successful runs required for L2.
const DefaultReplays = 2

// Verifier is a reusable verification engine. Configure Replays and Timeout
// before calling Verify; zero values select the defaults.
type Verifier struct {
	Executor Executor
	Replays  int
	Timeout  time.Duration
}

// New returns a Verifier with DefaultReplays and a 30s per-replay timeout.
func New(executor Executor) *Verifier {
	return &Verifier{Executor: executor, Replays: DefaultReplays, Timeout: 30 * time.Second}
}

// Verify runs the replay, expected-result, determinism and optional negative
// control checks and returns a canonical evidence record.
func (v *Verifier) Verify(ctx context.Context, req Request) Verdict {
	if ctx == nil {
		ctx = context.Background()
	}
	poc := req.POC
	if strings.TrimSpace(poc.Module) == "" {
		poc.Module = evidence.ModuleAudit
	}
	if strings.TrimSpace(poc.Action) == "" {
		poc.Action = "exploit.verify"
	}
	verdict := Verdict{
		Status:        evidence.StatusRejected,
		EvidenceLevel: evidence.LevelL1,
		PocRef:        strings.TrimSpace(poc.Ref),
		Replays:       0,
	}
	record := evidence.Record{
		Module:        poc.Module,
		Target:        poc.Target,
		Action:        poc.Action,
		EvidenceLevel: evidence.LevelL1,
		PocRef:        poc.Ref,
		SessionID:     poc.SessionID,
		Status:        evidence.StatusRejected,
	}.Normalize(req.HighRisk)

	fail := func(status, level, reason string, checks ...Check) Verdict {
		verdict.Verified = false
		verdict.Status = status
		verdict.EvidenceLevel = level
		verdict.Reason = reason
		verdict.Checks = append(verdict.Checks, checks...)
		record.EvidenceLevel = level
		record.Status = status
		record.PocRef = strings.TrimSpace(poc.Ref)
		record = record.Normalize(req.HighRisk)
		verdict.Evidence = record
		return verdict
	}

	// Structural checks first: invalid requests never reach the executor.
	if strings.TrimSpace(poc.Ref) == "" {
		return fail(evidence.StatusRejected, evidence.LevelL1, "poc_ref is required for formal verification")
	}
	if !evidence.ValidModule(poc.Module) {
		return fail(evidence.StatusRejected, evidence.LevelL1, fmt.Sprintf("unknown module %q", poc.Module))
	}
	if strings.TrimSpace(poc.Target) == "" || strings.TrimSpace(poc.Action) == "" || strings.TrimSpace(poc.SessionID) == "" {
		return fail(evidence.StatusRejected, evidence.LevelL1, "target, action and session_id are required")
	}
	if v == nil || v.Executor == nil {
		return fail(evidence.StatusRejected, evidence.LevelL1, "executor is not configured")
	}
	replays := v.Replays
	if replays <= 0 {
		replays = DefaultReplays
	}
	if replays > 16 {
		replays = 16
	}
	expectedExit := 0
	if poc.ExpectedExitCode != nil {
		expectedExit = *poc.ExpectedExitCode
	}

	outputs := make([]string, 0, replays)
	allPassed := true
	var firstFailure string
	for replay := 0; replay < replays; replay++ {
		if err := ctx.Err(); err != nil {
			status := evidence.StatusRejected
			if errors.Is(err, context.DeadlineExceeded) {
				status = evidence.StatusTimeout
			}
			return fail(status, evidence.LevelL1, fmt.Sprintf("verification canceled before replay %d: %v", replay+1, err))
		}
		result, err := v.executeReplay(ctx, poc, replay)
		if err != nil {
			status := evidence.StatusRejected
			if errors.Is(err, context.DeadlineExceeded) || result.TimedOut {
				status = evidence.StatusTimeout
			}
			verdict.Replays = replay
			return fail(status, evidence.LevelL1, fmt.Sprintf("replay %d failed to execute: %v", replay+1, err))
		}
		if result.TimedOut {
			verdict.Replays = replay
			return fail(evidence.StatusTimeout, evidence.LevelL1, fmt.Sprintf("replay %d timed out", replay+1))
		}
		outputs = append(outputs, strings.TrimSpace(result.Output))
		passed, detail := checkOutput(result, poc, expectedExit)
		verdict.Checks = append(verdict.Checks, Check{
			Name:   fmt.Sprintf("replay_%d", replay+1),
			Passed: passed,
			Detail: detail,
		})
		verdict.Replays = replay + 1
		if !passed {
			allPassed = false
			if firstFailure == "" {
				firstFailure = fmt.Sprintf("replay %d: %s", replay+1, detail)
			}
		}
	}

	deterministic := true
	for i := 1; i < len(outputs); i++ {
		if outputs[i] != outputs[0] {
			deterministic = false
			break
		}
	}
	verdict.Deterministic = deterministic
	verdict.Checks = append(verdict.Checks, Check{
		Name:   "deterministic_replay",
		Passed: deterministic,
		Detail: fmt.Sprintf("%d replays compared", len(outputs)),
	})
	if !allPassed {
		return fail(evidence.StatusUnverified, evidence.LevelL1, firstFailure)
	}
	if !deterministic {
		return fail(evidence.StatusUnverified, evidence.LevelL1, "replays produced different output")
	}

	level := evidence.LevelL1
	if replays >= 2 {
		level = evidence.LevelL2
	}
	controlPassed := false
	if req.Control != nil {
		control := *req.Control
		if strings.TrimSpace(control.Ref) == "" {
			control.Ref = poc.Ref + ":control"
		}
		if strings.TrimSpace(control.Module) == "" {
			control.Module = poc.Module
		}
		if strings.TrimSpace(control.Action) == "" {
			control.Action = poc.Action + ".control"
		}
		if strings.TrimSpace(control.SessionID) == "" {
			control.SessionID = poc.SessionID
		}
		result, err := v.executeReplay(ctx, control, 0)
		switch {
		case err != nil:
			status := evidence.StatusRejected
			if errors.Is(err, context.DeadlineExceeded) || result.TimedOut {
				status = evidence.StatusTimeout
			}
			return fail(status, evidence.LevelL1, fmt.Sprintf("negative control failed to execute: %v", err))
		case result.TimedOut:
			return fail(evidence.StatusTimeout, evidence.LevelL1, "negative control timed out")
		}
		controlOutput := strings.TrimSpace(result.Output)
		indicator := strings.TrimSpace(poc.ExpectedSubstring)
		if indicator == "" {
			verdict.Checks = append(verdict.Checks, Check{
				Name:   "negative_control",
				Passed: false,
				Detail: "expected_substring is required to evaluate a differential control",
			})
		} else if strings.Contains(controlOutput, indicator) {
			verdict.Checks = append(verdict.Checks, Check{
				Name:   "negative_control",
				Passed: false,
				Detail: "control run produced the exploit indicator",
			})
		} else {
			controlPassed = true
			verdict.Checks = append(verdict.Checks, Check{
				Name:   "negative_control",
				Passed: true,
				Detail: "control run did not produce the exploit indicator",
			})
		}
	}
	if controlPassed && replays >= 2 {
		level = evidence.LevelL3
		verdict.Checks = append(verdict.Checks, Check{Name: "evidence_level", Passed: true, Detail: "L3 replay + negative control"})
	} else if level == evidence.LevelL2 {
		verdict.Checks = append(verdict.Checks, Check{Name: "evidence_level", Passed: true, Detail: "L2 reproducible replay"})
	} else {
		verdict.Checks = append(verdict.Checks, Check{Name: "evidence_level", Passed: true, Detail: "L1 single replay"})
	}

	record.EvidenceLevel = level
	record.Status = evidence.StatusConfirmed
	record = record.Normalize(req.HighRisk)
	if err := record.Validate(); err != nil {
		return fail(evidence.StatusRejected, evidence.LevelL1, fmt.Sprintf("invalid evidence record: %v", err))
	}
	verdict.Verified = true
	verdict.Status = evidence.StatusConfirmed
	verdict.EvidenceLevel = level
	verdict.Evidence = record
	verdict.Reason = "reproducible proof verified"
	return verdict
}

func (v *Verifier) executeReplay(ctx context.Context, poc POC, replay int) (RunResult, error) {
	execCtx := ctx
	var cancel context.CancelFunc
	if v.Timeout > 0 {
		execCtx, cancel = context.WithTimeout(ctx, v.Timeout)
		defer cancel()
	}
	return v.Executor.Execute(execCtx, poc, replay)
}

func checkOutput(result RunResult, poc POC, expectedExit int) (bool, string) {
	if result.ExitCode != expectedExit {
		return false, fmt.Sprintf("exit code %d != expected %d", result.ExitCode, expectedExit)
	}
	output := strings.TrimSpace(result.Output)
	if expected := poc.ExpectedSubstring; expected != "" && !strings.Contains(output, expected) {
		return false, fmt.Sprintf("output missing expected substring %q", expected)
	}
	if forbidden := poc.ForbiddenSubstring; forbidden != "" && strings.Contains(output, forbidden) {
		return false, fmt.Sprintf("output contains forbidden substring %q", forbidden)
	}
	return true, "exit code and output indicators matched"
}
