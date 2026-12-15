package backend_havoc

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/core/c2"
)

type fakeClient struct {
	sessions []c2.Session
	listener c2.Listener
	result   c2.TaskResult
	err      error
	closed   bool
	gotSess  string
	gotAct   string
	gotArgs  []string
	gotTO    time.Duration
}

func (f *fakeClient) ListAgents(context.Context) ([]c2.Session, error) { return f.sessions, f.err }
func (f *fakeClient) CreateListener(_ context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	return f.listener, f.err
}
func (f *fakeClient) Task(_ context.Context, agentID, action string, args []string, timeout time.Duration) (c2.TaskResult, error) {
	f.gotSess, f.gotAct, f.gotArgs, f.gotTO = agentID, action, args, timeout
	return f.result, f.err
}
func (f *fakeClient) Close() error { f.closed = true; return f.err }

func TestHavocAdapter(t *testing.T) {
	fc := &fakeClient{sessions: []c2.Session{{ID: "a1"}}, listener: c2.Listener{ID: "l1"}, result: c2.TaskResult{ExitCode: 3}}
	a, err := New(fc)
	if err != nil || a.Name() != "havoc" {
		t.Fatalf("new: %v", err)
	}
	if !reflect.DeepEqual(a.Capabilities(), []string{"sessions", "listeners", "command", "upload", "download", "opsec-profile"}) {
		t.Fatal("capabilities changed")
	}
	if ss, err := a.ListSessions(context.Background()); err != nil || len(ss) != 1 {
		t.Fatalf("list: %v", err)
	}
	if l, err := a.CreateListener(context.Background(), c2.ListenerSpec{Name: "n", Protocol: "tcp"}); err != nil || l.ID != "l1" {
		t.Fatalf("listener: %v", err)
	}
	args := []string{"id"}
	if _, err := a.Task(context.Background(), c2.Task{SessionID: "a1", Action: "shell", Args: args, Timeout: 2 * time.Second}); err != nil {
		t.Fatalf("task: %v", err)
	}
	args[0] = "changed"
	if fc.gotSess != "a1" || fc.gotAct != "shell" || fc.gotArgs[0] != "id" || fc.gotTO != 2*time.Second {
		t.Fatalf("bad task dispatch: %+v", fc)
	}
	if err := a.Close(); err != nil || !fc.closed {
		t.Fatalf("close: %v", err)
	}
}

func TestHavocErrors(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("nil client should fail")
	}
	fc := &fakeClient{err: errors.New("down")}
	a, _ := New(fc)
	if _, err := a.CreateListener(context.Background(), c2.ListenerSpec{Name: "n", Protocol: "p"}); err == nil || !strings.Contains(err.Error(), "havoc create listener") {
		t.Fatalf("listener error: %v", err)
	}
	if _, err := a.Task(context.Background(), c2.Task{SessionID: "s", Action: "a"}); err == nil || !strings.Contains(err.Error(), "havoc task") {
		t.Fatalf("task error: %v", err)
	}
	if _, err := a.ListSessions(context.Background()); err == nil || !strings.Contains(err.Error(), "havoc list agents") {
		t.Fatalf("list error: %v", err)
	}
	var nilAdapter *Adapter
	if _, err := nilAdapter.Task(context.Background(), c2.Task{SessionID: "s", Action: "a"}); err == nil {
		t.Fatal("nil adapter should fail")
	}
}
