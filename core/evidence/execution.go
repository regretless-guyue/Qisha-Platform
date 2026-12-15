package evidence

import (
	"context"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
)

// FromExecutionEvent maps the execution audit chain event to a unified evidence
// record. Raw output and metadata values are never copied; only hashes and
// explicitly whitelisted invocation metadata are used.
func FromExecutionEvent(event execution.Event) Record {
	module := strings.ToLower(strings.TrimSpace(event.Module))
	if !ValidModule(module) {
		module = classifyTool(event.Tool)
	}
	status := StatusUnverified
	switch {
	case event.Type == "execution.completed" && event.ExitCode == 0 && !event.DryRun && event.Error == "":
		status = StatusConfirmed
	case event.TimedOut:
		status = StatusTimeout
	case event.Decision == "denied" || event.Decision == "approval_required" || event.Decision == "policy_error":
		status = StatusRejected
	}
	level := event.EvidenceLevel
	if level == "" {
		if event.Type == "execution.completed" && event.OutputHash != "" {
			level = LevelL2
		} else {
			level = LevelL1
		}
	}
	highRisk := false
	if rank, ok := event.Risk.Rank(); ok && rank >= 3 {
		highRisk = true
	}
	sessionID := strings.TrimSpace(event.SessionID)
	if sessionID == "" {
		sessionID = "unscoped"
	}
	record := Record{
		Module:        module,
		Target:        event.Target,
		Action:        event.Type + ":" + event.Tool,
		EvidenceLevel: level,
		PocRef:        strings.TrimSpace(event.PocRef),
		SessionID:     sessionID,
		Status:        status,
	}
	return record.Normalize(highRisk)
}

func classifyTool(tool string) string {
	lower := strings.ToLower(tool)
	switch {
	case strings.HasPrefix(lower, "c2."):
		return ModuleC2
	case strings.Contains(lower, "recon") || strings.HasPrefix(lower, "nmap") || strings.HasPrefix(lower, "httpx") || strings.HasPrefix(lower, "nuclei"):
		return ModuleRecon
	case strings.Contains(lower, "lateral") || strings.Contains(lower, "ad_"):
		return ModuleLateral
	case strings.Contains(lower, "defense") || strings.Contains(lower, "sigma"):
		return ModuleDefense
	default:
		return ModuleExec
	}
}

// ExecutionRecorder adapts the execution.Gateway evidence chain into the
// unified evidence bus. It can wrap another Recorder so the tamper-evident
// execution log remains intact.
type ExecutionRecorder struct {
	Next execution.Recorder
	Bus  *Bus
}

func NewExecutionRecorder(next execution.Recorder, bus *Bus) *ExecutionRecorder {
	return &ExecutionRecorder{Next: next, Bus: bus}
}

// Append satisfies execution.Recorder.
func (r *ExecutionRecorder) Append(ctx context.Context, event execution.Event) error {
	if r == nil {
		return nil
	}
	if r.Next != nil {
		if err := r.Next.Append(ctx, event); err != nil {
			return err
		}
	}
	if r.Bus != nil {
		r.Bus.Publish(ctx, FromExecutionEvent(event))
	}
	return nil
}
