// Package longhorizon implements an in-process, testable long-horizon
// orchestration engine for Qisha-Platform.
//
// The package is deliberately side-effect free: plans, commands, policies and
// execution are supplied through interfaces or callbacks. No real command is
// ever spawned by this package.
//
// Design references:
//   - PentestLLMAgent-style Task Dependency Graph (TDG) with dynamic replanning
//     and backtracking, hierarchical roles and knowledge-guided commands.
//   - AutoSec-Agent-style Planner-Summarizer-Validator (PSV) loop.
//
// The primary entry point is Controller. It owns a Graph (task definitions and
// runtime state), a Memory (relevance-aware compressed findings), checkpoint
// history and the pause/resume/abort/rollback state machine.
package longhorizon

import (
	"strings"

	"github.com/Autumn-27/artex/core/evidence"
)

// RiskLevel describes the potential impact of a command or finding.
type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

// NormalizeRisk canonicalizes a risk value. Empty values default to low.
func NormalizeRisk(value string) RiskLevel {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return RiskLow
	}
	return RiskLevel(value)
}

// Valid reports whether the risk value is one of the known levels.
func (r RiskLevel) Valid() bool {
	switch RiskLevel(strings.ToLower(strings.TrimSpace(string(r)))) {
	case RiskLow, RiskMedium, RiskHigh, RiskCritical:
		return true
	default:
		return false
	}
}

// HighRisk reports whether the finding/action is high or critical risk.
func (r RiskLevel) HighRisk() bool {
	r = RiskLevel(strings.ToLower(strings.TrimSpace(string(r))))
	return r == RiskHigh || r == RiskCritical
}

// TaskStatus is the lifecycle state of a TaskNode.
type TaskStatus string

const (
	// StatusPending means the task has not been scheduled yet. Refresh turns
	// pending tasks into ready or blocked based on their dependencies.
	StatusPending TaskStatus = "pending"
	// StatusBlocked means at least one dependency is not completed.
	StatusBlocked TaskStatus = "blocked"
	// StatusReady means all dependencies are completed and the task may run.
	StatusReady TaskStatus = "ready"
	// StatusRunning means the task has been dispatched to the Executor.
	StatusRunning TaskStatus = "running"
	// StatusCompleted means the task's action was validated successfully.
	StatusCompleted TaskStatus = "completed"
	// StatusFailed means the last attempt failed. Recovery (retry, replan or
	// backtracking) may reset the task to pending/ready.
	StatusFailed TaskStatus = "failed"
)

// Normalize canonicalizes a task status.
func (s TaskStatus) Normalize() TaskStatus {
	return TaskStatus(strings.ToLower(strings.TrimSpace(string(s))))
}

// Valid reports whether the task status is known.
func (s TaskStatus) Valid() bool {
	switch s.Normalize() {
	case StatusPending, StatusBlocked, StatusReady, StatusRunning, StatusCompleted, StatusFailed:
		return true
	default:
		return false
	}
}

// Command is a structured, in-process action descriptor. KnowledgeRef points at
// the executable knowledge entry that justified the command, but this package
// only carries the reference; it never executes commands itself.
type Command struct {
	ID           string         `json:"id,omitempty"`
	Name         string         `json:"name,omitempty"`
	Args         []string       `json:"args,omitempty"`
	Target       string         `json:"target,omitempty"`
	Risk         RiskLevel      `json:"risk,omitempty"`
	KnowledgeRef string         `json:"knowledge_ref,omitempty"`
	Description  string         `json:"description,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// DisplayName returns a stable human-readable command label.
func (c Command) DisplayName() string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	return strings.TrimSpace(c.ID)
}

// Clone returns a deep-enough copy for state isolation.
func (c Command) Clone() Command {
	out := c
	out.Args = cloneStrings(c.Args)
	out.Metadata = cloneMap(c.Metadata)
	return out
}

// TaskNode is a node in the Task Dependency Graph. Commands are ordered
// alternatives: the first attempt uses Commands[0], the second Commands[1],
// and so on, cycling when MaxAttempts exceeds the number of commands.
type TaskNode struct {
	ID           string         `json:"id"`
	Title        string         `json:"title,omitempty"`
	Description  string         `json:"description,omitempty"`
	Role         string         `json:"role,omitempty"`
	Dependencies []string       `json:"dependencies,omitempty"`
	Status       TaskStatus     `json:"status"`
	Attempts     int            `json:"attempts"`
	MaxAttempts  int            `json:"max_attempts,omitempty"`
	Commands     []Command      `json:"commands,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
	LastError    string         `json:"last_error,omitempty"`
}

// Clone returns a deep-enough copy for state isolation.
func (n TaskNode) Clone() TaskNode {
	out := n
	out.Dependencies = cloneStrings(n.Dependencies)
	out.Commands = cloneCommands(n.Commands)
	out.Metadata = cloneMap(n.Metadata)
	return out
}

// AttemptLimit is the effective maximum number of attempts. A zero MaxAttempts
// means one attempt per alternative command (at least one).
func (n TaskNode) AttemptLimit() int {
	if n.MaxAttempts > 0 {
		return n.MaxAttempts
	}
	if len(n.Commands) > 0 {
		return len(n.Commands)
	}
	return 1
}

// CommandForAttempt returns the command for a 1-based attempt number.
func (n TaskNode) CommandForAttempt(attempt int) (Command, bool) {
	if len(n.Commands) == 0 {
		return Command{}, false
	}
	if attempt < 1 {
		attempt = 1
	}
	idx := (attempt - 1) % len(n.Commands)
	return n.Commands[idx].Clone(), true
}

// Finding is a normalized finding kept in working memory. The evidence fields
// follow core/evidence.Record so the high-risk evidence rule can be enforced
// through evidence.Record.Normalize(true).
type Finding struct {
	ID            string    `json:"id,omitempty"`
	TaskID        string    `json:"task_id,omitempty"`
	Role          string    `json:"role,omitempty"`
	Content       string    `json:"content"`
	Relevance     float64   `json:"relevance"`
	Risk          RiskLevel `json:"risk,omitempty"`
	EvidenceLevel string    `json:"evidence_level,omitempty"`
	PocRef        string    `json:"poc_ref,omitempty"`
	Status        string    `json:"status,omitempty"`
	Tags          []string  `json:"tags,omitempty"`
}

// Clone returns a copy safe to store in memory/checkpoints.
func (f Finding) Clone() Finding {
	out := f
	out.Tags = cloneStrings(f.Tags)
	return out
}

// NormalizeFinding canonicalizes a finding and applies the evidence rule: a
// confirmed high/critical finding without poc_ref is downgraded to unverified.
func NormalizeFinding(f Finding, module, target, action, sessionID string) Finding {
	f = f.Clone()
	f.Content = strings.TrimSpace(f.Content)
	f.Risk = NormalizeRisk(string(f.Risk))
	record := evidence.Record{
		Module:        module,
		Target:        target,
		Action:        action,
		EvidenceLevel: f.EvidenceLevel,
		PocRef:        f.PocRef,
		SessionID:     sessionID,
		Status:        f.Status,
	}.Normalize(f.Risk.HighRisk())
	f.EvidenceLevel = record.EvidenceLevel
	f.PocRef = record.PocRef
	f.Status = record.Status
	switch {
	case f.Relevance < 0:
		f.Relevance = 0
	case f.Relevance > 1:
		f.Relevance = 1
	}
	return f
}

// Action is the pre-execution view of a task command handed to Validator.
type Action struct {
	TaskID    string         `json:"task_id"`
	TaskTitle string         `json:"task_title,omitempty"`
	Role      string         `json:"role,omitempty"`
	Module    string         `json:"module,omitempty"`
	Target    string         `json:"target,omitempty"`
	Command   Command        `json:"command"`
	Risk      RiskLevel      `json:"risk,omitempty"`
	Attempt   int            `json:"attempt,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// EffectiveRisk resolves the risk from metadata (if present), then the action
// risk and finally the command risk.
func (a Action) EffectiveRisk() RiskLevel {
	if a.Metadata != nil {
		if v, ok := a.Metadata["risk"]; ok {
			switch typed := v.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return NormalizeRisk(typed)
				}
			case RiskLevel:
				if strings.TrimSpace(string(typed)) != "" {
					return NormalizeRisk(string(typed))
				}
			}
		}
	}
	if strings.TrimSpace(string(a.Risk)) != "" {
		return NormalizeRisk(string(a.Risk))
	}
	return NormalizeRisk(string(a.Command.Risk))
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneCommands(in []Command) []Command {
	if in == nil {
		return nil
	}
	out := make([]Command, len(in))
	for i := range in {
		out[i] = in[i].Clone()
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func mergeMetadata(base, override map[string]any) map[string]any {
	if base == nil && override == nil {
		return nil
	}
	out := cloneMap(base)
	if out == nil {
		out = make(map[string]any)
	}
	for k, v := range override {
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}
