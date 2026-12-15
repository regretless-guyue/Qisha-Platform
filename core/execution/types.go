// Package execution is the single execution boundary for Qisha modules.
// Every external command is authorised by a policy, executed by an executor
// (normally the sandbox adapter), and recorded in the evidence chain.
package execution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Risk is the coarse risk grade attached to a tool invocation.
type Risk string

const (
	RiskNone     Risk = "none"
	RiskLow      Risk = "low"
	RiskMedium   Risk = "medium"
	RiskHigh     Risk = "high"
	RiskCritical Risk = "critical"
)

var (
	ErrInvalidRequest   = errors.New("invalid execution request")
	ErrDenied           = errors.New("execution denied by policy")
	ErrApprovalRequired = errors.New("execution approval required")
	ErrNoExecutor       = errors.New("execution executor is not configured")
)

func (r Risk) Valid() bool {
	_, ok := r.Rank()
	return ok
}

// Rank returns the ordered severity of a risk grade.
func (r Risk) Rank() (int, bool) {
	switch strings.ToLower(strings.TrimSpace(string(r))) {
	case string(RiskNone), "off":
		return 0, true
	case string(RiskLow):
		return 1, true
	case string(RiskMedium):
		return 2, true
	case string(RiskHigh):
		return 3, true
	case string(RiskCritical):
		return 4, true
	default:
		return 0, false
	}
}

// Request describes one executable command. Tool and Args are passed as an
// argv vector; no shell interpolation is performed by this package.
type Request struct {
	TaskID     string            `json:"task_id"`
	Actor      string            `json:"actor"`
	Tool       string            `json:"tool"`
	Target     string            `json:"target"`
	Args       []string          `json:"args"`
	Risk       Risk              `json:"risk"`
	Timeout    time.Duration     `json:"timeout"`
	ApprovalID string            `json:"approval_id,omitempty"`
	DryRun     bool              `json:"dry_run,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

func (r Request) Validate() error {
	if strings.TrimSpace(r.TaskID) == "" {
		return fmt.Errorf("%w: task_id is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(r.Actor) == "" {
		return fmt.Errorf("%w: actor is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(r.Tool) == "" {
		return fmt.Errorf("%w: tool is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(r.Target) == "" {
		return fmt.Errorf("%w: target is required", ErrInvalidRequest)
	}
	if !r.Risk.Valid() {
		return fmt.Errorf("%w: unknown risk grade %q", ErrInvalidRequest, r.Risk)
	}
	if r.Timeout < 0 {
		return fmt.Errorf("%w: timeout must not be negative", ErrInvalidRequest)
	}
	return nil
}

// ArgsHash returns a stable fingerprint of the argv vector without retaining
// potentially sensitive arguments in the evidence log.
func ArgsHash(args []string) string {
	h := sha256.New()
	for _, arg := range args {
		h.Write([]byte(fmt.Sprintf("%d:", len(arg))))
		h.Write([]byte(arg))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Result is the outcome of an execution.
type Result struct {
	Output    string        `json:"output,omitempty"`
	ExitCode  int           `json:"exit_code"`
	TimedOut  bool          `json:"timed_out,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Duration  time.Duration `json:"duration"`
	DryRun    bool          `json:"dry_run,omitempty"`
}

// Decision is returned by a Policy. NeedsApproval means a correctly verified
// approval identifier is still required before execution may proceed.
type Decision struct {
	Allowed       bool   `json:"allowed"`
	NeedsApproval bool   `json:"needs_approval,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// Policy authorises a request before anything is executed.
type Policy interface {
	Authorize(ctx context.Context, req Request) (Decision, error)
}

// Executor carries out an already-authorised request.
type Executor interface {
	Execute(ctx context.Context, req Request) (Result, error)
}

// Event is one append-only evidence record. Output is represented by a hash,
// never by its raw content.
type Event struct {
	ID           string    `json:"id"`
	Type         string    `json:"type"`
	Time         time.Time `json:"time"`
	TaskID       string    `json:"task_id"`
	Actor        string    `json:"actor"`
	Tool         string    `json:"tool"`
	Target       string    `json:"target"`
	Risk         Risk      `json:"risk"`
	ArgsHash     string    `json:"args_hash"`
	Argc         int       `json:"argc"`
	ApprovalID   string    `json:"approval_id,omitempty"`
	Allowed      bool      `json:"allowed"`
	Decision     string    `json:"decision,omitempty"`
	OutputHash   string    `json:"output_hash,omitempty"`
	OutputBytes  int       `json:"output_bytes,omitempty"`
	ExitCode     int       `json:"exit_code,omitempty"`
	TimedOut     bool      `json:"timed_out,omitempty"`
	Truncated    bool      `json:"truncated,omitempty"`
	DryRun       bool      `json:"dry_run,omitempty"`
	DurationMS   int64     `json:"duration_ms,omitempty"`
	Error        string    `json:"error,omitempty"`
	PrevHash     string    `json:"prev_hash,omitempty"`
	Hash         string    `json:"hash,omitempty"`
	MetadataHash string    `json:"metadata_hash,omitempty"`
	// The following fields are explicitly whitelisted invocation metadata used
	// to project execution events into the unified evidence schema. They must
	// never be populated with secrets or raw output.
	Module        string `json:"module,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	PocRef        string `json:"poc_ref,omitempty"`
	EvidenceLevel string `json:"evidence_level,omitempty"`
}

// Recorder appends evidence records. Implementations must be safe for
// concurrent use.
type Recorder interface {
	Append(ctx context.Context, event Event) error
}
