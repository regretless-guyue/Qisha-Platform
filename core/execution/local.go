package execution

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// LocalExecutor runs an allowlisted executable directly on the host without a
// shell. It is only used when the sandbox is explicitly configured in local
// mode; callers must not select it as a silent fallback from a broken Docker
// sandbox.
type LocalExecutor struct {
	WorkDir        string
	DefaultTimeout time.Duration
	MaxOutput      int
}

// Execute implements Executor. Args are always passed as an argv vector; no
// shell metacharacter interpretation takes place.
func (e *LocalExecutor) Execute(ctx context.Context, req Request) (Result, error) {
	if e == nil {
		return Result{}, errors.New("local executor: not configured")
	}
	if err := req.Validate(); err != nil {
		return Result{}, err
	}
	name := strings.TrimSpace(req.Tool)
	if name == "" {
		return Result{}, errors.New("local executor: tool is empty")
	}
	// Reject path traversal and explicit paths: the catalog names a bare
	// executable and PATH resolution selects the installed binary.
	if name != req.Tool || strings.ContainsAny(name, `/\\`) {
		return Result{}, fmt.Errorf("local executor: executable %q must be a bare name", req.Tool)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return Result{}, fmt.Errorf("local executor: executable %q was not found in PATH: %w", name, err)
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = e.DefaultTimeout
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	maxOutput := e.MaxOutput
	if maxOutput <= 0 {
		maxOutput = 2 << 20
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, path, req.Args...)
	if e.WorkDir != "" {
		cmd.Dir = e.WorkDir
	}
	out := &limitedBuffer{limit: maxOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	// Do not leak inherited stdin to a long-running tool.
	cmd.Stdin = nil
	// Best-effort cleanup of child processes on context cancellation.
	cmd.WaitDelay = 3 * time.Second
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = localSysProcAttr()
	}
	started := time.Now()
	runErr := cmd.Run()
	res := Result{
		Output:    out.String(),
		ExitCode:  0,
		Truncated: out.truncated,
		Duration:  time.Since(started),
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if runCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			// A non-zero exit is a tool result, not an infrastructure failure;
			// preserve stdout/stderr and return the exit code to the caller.
			return res, nil
		}
		return res, fmt.Errorf("local executor: %w", runErr)
	}
	return res, nil
}

// limitedBuffer keeps at most limit bytes of combined stdout/stderr.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if w.buf.Len() >= w.limit {
		w.truncated = true
		return n, nil
	}
	room := w.limit - w.buf.Len()
	if len(p) > room {
		w.truncated = true
		p = p[:room]
	}
	_, _ = w.buf.Write(p)
	return n, nil
}

func (w *limitedBuffer) String() string { return w.buf.String() }
