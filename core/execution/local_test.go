package execution

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestLocalExecutorHelperProcess is invoked as a subprocess by the tests below.
// It is skipped during a normal test run.
func TestLocalExecutorHelperProcess(t *testing.T) {
	if os.Getenv("QISHA_LOCAL_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(args) {
		fmt.Fprintln(os.Stderr, "helper: missing mode")
		os.Exit(2)
	}
	mode := args[idx+1]
	rest := args[idx+2:]
	switch mode {
	case "echo":
		fmt.Fprint(os.Stdout, strings.Join(rest, "|"))
	case "fail":
		fmt.Fprint(os.Stdout, "boom")
		os.Exit(3)
	case "sleep":
		time.Sleep(5 * time.Second)
	case "large":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("A"), 5000))
	case "cwd":
		wd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		fmt.Fprint(os.Stdout, wd)
	default:
		fmt.Fprintf(os.Stderr, "helper: unknown mode %q", mode)
		os.Exit(2)
	}
	os.Exit(0)
}

// installHelper copies the test binary into a temporary directory and puts that
// directory at the front of PATH, so LocalExecutor can resolve a bare name.
func installHelper(t *testing.T) (name string, restore func()) {
	t.Helper()
	src, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	name = "qisha-helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
		t.Fatalf("copy test binary: %v", err)
	}
	oldPath := os.Getenv("PATH")
	sep := string(os.PathListSeparator)
	t.Setenv("PATH", dir+sep+oldPath)
	t.Setenv("QISHA_LOCAL_HELPER", "1")
	return strings.TrimSuffix(name, ".exe"), func() {}
}

func localTestRequest(tool string, args ...string) Request {
	return Request{
		TaskID: "local-test",
		Actor:  "tester",
		Tool:   tool,
		Target: "fixture.local",
		Args:   args,
		Risk:   RiskLow,
	}
}

func TestLocalExecutorRunsArgvWithoutShell(t *testing.T) {
	helper, _ := installHelper(t)
	ex := &LocalExecutor{DefaultTimeout: 5 * time.Second}
	res, err := ex.Execute(context.Background(), localTestRequest(helper,
		"-test.run=TestLocalExecutorHelperProcess", "--", "echo", "hello", ";echo pwned"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got, want := res.Output, "hello|;echo pwned"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestLocalExecutorNonZeroExitIsResult(t *testing.T) {
	helper, _ := installHelper(t)
	ex := &LocalExecutor{}
	res, err := ex.Execute(context.Background(), localTestRequest(helper,
		"-test.run=TestLocalExecutorHelperProcess", "--", "fail"))
	if err != nil {
		t.Fatalf("Execute returned infrastructure error: %v", err)
	}
	if res.ExitCode != 3 || res.Output != "boom" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestLocalExecutorTimeoutAndTruncation(t *testing.T) {
	helper, _ := installHelper(t)
	ex := &LocalExecutor{MaxOutput: 16}
	req := localTestRequest(helper, "-test.run=TestLocalExecutorHelperProcess", "--", "sleep")
	req.Timeout = 200 * time.Millisecond
	started := time.Now()
	res, err := ex.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("timeout Execute: %v", err)
	}
	if !res.TimedOut || res.ExitCode != -1 {
		t.Fatalf("expected timeout result, got %+v", res)
	}
	if time.Since(started) > 4*time.Second {
		t.Fatalf("timeout took too long: %s", time.Since(started))
	}

	req = localTestRequest(helper, "-test.run=TestLocalExecutorHelperProcess", "--", "large")
	req.Timeout = 5 * time.Second
	res, err = ex.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("large Execute: %v", err)
	}
	if !res.Truncated || len(res.Output) != 16 {
		t.Fatalf("expected 16-byte truncated output, got truncated=%v len=%d", res.Truncated, len(res.Output))
	}
}

func TestLocalExecutorWorkDir(t *testing.T) {
	helper, _ := installHelper(t)
	dir := t.TempDir()
	ex := &LocalExecutor{WorkDir: dir}
	res, err := ex.Execute(context.Background(), localTestRequest(helper,
		"-test.run=TestLocalExecutorHelperProcess", "--", "cwd"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.TrimSpace(res.Output) != strings.TrimSpace(dir) {
		t.Fatalf("cwd = %q, want %q", res.Output, dir)
	}
}

func TestLocalExecutorRejectsPathsAndMissingBinary(t *testing.T) {
	ex := &LocalExecutor{}
	if _, err := ex.Execute(context.Background(), localTestRequest("cmd/echo")); err == nil {
		t.Fatal("expected path-like executable to be rejected")
	}
	if _, err := ex.Execute(context.Background(), localTestRequest(`..\\echo`)); err == nil {
		t.Fatal("expected backslash path to be rejected")
	}
	if _, err := ex.Execute(context.Background(), localTestRequest("qisha-definitely-missing-binary-xyz")); err == nil {
		t.Fatal("expected missing executable error")
	}
}
