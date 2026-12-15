package execution

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Autumn-27/artex/internal/sandbox"
)

// SandboxManager is the subset of internal/sandbox.Manager needed by the
// adapter. It is an interface so policy and evidence tests do not need a
// running container runtime.
type SandboxManager interface {
	Enabled() bool
	Exec(ctx context.Context, target sandbox.Target, spec sandbox.ExecSpec) sandbox.ExecResult
}

// SandboxExecutor runs argv vectors inside the existing Qisha/ARTEX sandbox.
type SandboxExecutor struct {
	Manager        SandboxManager
	Scope          sandbox.Scope
	DefaultTimeout time.Duration
	MaxOutput      int
}

// Execute implements Executor. A disabled sandbox manager is a hard error: this
// adapter never falls back to unsandboxed host execution.
func (e *SandboxExecutor) Execute(ctx context.Context, req Request) (Result, error) {
	if e == nil || e.Manager == nil {
		return Result{}, errors.New("sandbox executor: manager is not configured")
	}
	if !e.Manager.Enabled() {
		return Result{}, errors.New("sandbox executor: sandbox is disabled")
	}
	scope := e.Scope
	if scope == "" {
		scope = sandbox.ScopeTask
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = e.DefaultTimeout
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	started := time.Now()
	argv := append([]string{req.Tool}, req.Args...)
	execResult := e.Manager.Exec(ctx, sandbox.Target{Scope: scope, OwnerID: req.TaskID}, sandbox.ExecSpec{
		Cmd:         argv,
		Timeout:     timeout,
		MaxOutput:   e.MaxOutput,
		KillOnAbort: true,
	})
	result := Result{
		Output:    execResult.Output,
		ExitCode:  execResult.ExitCode,
		TimedOut:  execResult.TimedOut,
		Truncated: execResult.OutputTruncated,
		Duration:  time.Since(started),
	}
	if execResult.Err != nil {
		return result, fmt.Errorf("sandbox exec: %w", execResult.Err)
	}
	return result, nil
}
