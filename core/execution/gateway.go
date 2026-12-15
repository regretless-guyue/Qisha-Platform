package execution

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Gateway is the only supported path from Qisha modules to an executor.
type Gateway struct {
	policy   Policy
	executor Executor
	recorder Recorder
	now      func() time.Time
	newID    func() string
}

// NewGateway fails closed when any of the three collaborators is missing.
func NewGateway(policy Policy, executor Executor, recorder Recorder) (*Gateway, error) {
	if policy == nil {
		return nil, errors.New("execution gateway: policy is required")
	}
	if executor == nil {
		return nil, fmt.Errorf("%w", ErrNoExecutor)
	}
	if recorder == nil {
		return nil, errors.New("execution gateway: evidence recorder is required")
	}
	return &Gateway{policy: policy, executor: executor, recorder: recorder, now: time.Now, newID: randomID}, nil
}

// Execute authorises, records, runs and records the completion of a request.
// Dry-run requests stop after authorisation and the request evidence record.
func (g *Gateway) Execute(ctx context.Context, req Request) (Result, error) {
	if g == nil {
		return Result{}, fmt.Errorf("%w: gateway is nil", ErrNoExecutor)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := req.Validate(); err != nil {
		return Result{}, err
	}
	event := g.eventFor(req)
	decision, policyErr := g.policy.Authorize(ctx, req)
	if policyErr != nil {
		event.Decision = "policy_error"
		event.Error = policyErr.Error()
		recErr := g.append(ctx, event)
		return Result{}, errors.Join(fmt.Errorf("execution gateway: policy error: %w", policyErr), recErr)
	}
	if decision.NeedsApproval && strings.TrimSpace(req.ApprovalID) == "" {
		event.Decision = "approval_required"
		event.Error = decision.Reason
		if recErr := g.append(ctx, event); recErr != nil {
			return Result{}, errors.Join(ErrApprovalRequired, recErr)
		}
		return Result{}, fmt.Errorf("%w: %s", ErrApprovalRequired, decision.Reason)
	}
	if !decision.Allowed {
		event.Decision = "denied"
		event.Error = decision.Reason
		if recErr := g.append(ctx, event); recErr != nil {
			return Result{}, errors.Join(fmt.Errorf("%w: %s", ErrDenied, decision.Reason), recErr)
		}
		return Result{}, fmt.Errorf("%w: %s", ErrDenied, decision.Reason)
	}

	event.Allowed = true
	event.Decision = decision.Reason
	event.Type = "execution.requested"
	event.DryRun = req.DryRun
	if err := g.append(ctx, event); err != nil {
		return Result{}, fmt.Errorf("execution gateway: request evidence was not recorded: %w", err)
	}
	if req.DryRun {
		result := Result{DryRun: true}
		done := event
		done.Type = "execution.dry_run"
		done.OutputHash = hashString("")
		done.OutputBytes = 0
		done.ExitCode = 0
		if err := g.append(ctx, done); err != nil {
			return result, fmt.Errorf("execution gateway: dry-run evidence was not recorded: %w", err)
		}
		return result, nil
	}

	started := g.now()
	result, execErr := g.executor.Execute(ctx, req)
	elapsed := g.now().Sub(started)
	if result.Duration <= 0 {
		result.Duration = elapsed
	}

	done := event
	done.Type = "execution.completed"
	if execErr != nil {
		done.Type = "execution.failed"
		done.Error = execErr.Error()
	}
	done.OutputHash = hashString(result.Output)
	done.OutputBytes = len(result.Output)
	done.ExitCode = result.ExitCode
	done.TimedOut = result.TimedOut
	done.Truncated = result.Truncated
	done.DurationMS = result.Duration.Milliseconds()
	if result.DryRun {
		done.DryRun = true
	}
	recErr := g.append(ctx, done)
	if execErr != nil {
		return result, errors.Join(fmt.Errorf("execution gateway: executor failed: %w", execErr), recErr)
	}
	if recErr != nil {
		return result, fmt.Errorf("execution gateway: completion evidence was not recorded: %w", recErr)
	}
	return result, nil
}

func (g *Gateway) eventFor(req Request) Event {
	if g.now == nil {
		g.now = time.Now
	}
	if g.newID == nil {
		g.newID = randomID
	}
	return Event{
		ID:            g.newID(),
		Type:          "execution.requested",
		Time:          g.now().UTC(),
		TaskID:        req.TaskID,
		Actor:         req.Actor,
		Tool:          req.Tool,
		Target:        req.Target,
		Risk:          req.Risk,
		ArgsHash:      ArgsHash(req.Args),
		Argc:          len(req.Args),
		ApprovalID:    req.ApprovalID,
		MetadataHash:  hashMetadata(req.Metadata),
		Module:        strings.TrimSpace(req.Metadata["module"]),
		SessionID:     strings.TrimSpace(req.Metadata["session_id"]),
		PocRef:        strings.TrimSpace(req.Metadata["poc_ref"]),
		EvidenceLevel: strings.TrimSpace(req.Metadata["evidence_level"]),
	}
}

func (g *Gateway) append(ctx context.Context, event Event) error {
	if g.recorder == nil {
		return errors.New("evidence recorder is nil")
	}
	return g.recorder.Append(ctx, event)
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hashMetadata(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Small insertion sort keeps the fingerprint stable without adding a
	// dependency on maps ordering.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(fmt.Sprintf("%d:%s=%d:%s\n", len(k), k, len(m[k]), m[k])))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// MemoryRecorder is a concurrency-safe recorder useful for tests and embedded
// use. It never stores raw outputs, only the Events it receives.
type MemoryRecorder struct {
	mu     sync.Mutex
	events []Event
	fail   error
}

func NewMemoryRecorder() *MemoryRecorder { return &MemoryRecorder{} }

func (m *MemoryRecorder) SetFailure(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

func (m *MemoryRecorder) Append(_ context.Context, event Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.events = append(m.events, event)
	return nil
}

func (m *MemoryRecorder) Events() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event(nil), m.events...)
}
