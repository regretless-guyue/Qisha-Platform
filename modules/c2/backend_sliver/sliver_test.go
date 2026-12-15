package backend_sliver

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
	gotSpec  c2.ListenerSpec
	gotArgs  []string
	gotSess  string
	gotAct   string
	gotTO    time.Duration
}

func (f *fakeClient) ListSessions(context.Context) ([]c2.Session, error) { return f.sessions, f.err }
func (f *fakeClient) CreateListener(_ context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	f.gotSpec = spec
	return f.listener, f.err
}
func (f *fakeClient) Execute(_ context.Context, sessionID, action string, args []string, timeout time.Duration) (c2.TaskResult, error) {
	f.gotSess, f.gotAct, f.gotArgs, f.gotTO = sessionID, action, args, timeout
	return f.result, f.err
}
func (f *fakeClient) Close() error {
	f.closed = true
	return f.err
}

func TestAdapterOperations(t *testing.T) {
	fc := &fakeClient{
		sessions: []c2.Session{{ID: "s1", Host: "h1"}},
		listener: c2.Listener{ID: "l1", Name: "http", Protocol: "http"},
		result:   c2.TaskResult{Output: "done", ExitCode: 0},
	}
	a, err := New(fc)
	if err != nil || a.Name() != "sliver" {
		t.Fatalf("new: %+v %v", a, err)
	}
	if !reflect.DeepEqual(a.Capabilities(), []string{"sessions", "listeners", "command", "upload", "download", "portfwd", "pivot"}) {
		t.Fatal("capabilities changed")
	}
	ss, err := a.ListSessions(context.Background())
	if err != nil || len(ss) != 1 || ss[0].ID != "s1" {
		t.Fatalf("list: %+v %v", ss, err)
	}
	spec := c2.ListenerSpec{Name: "http", Protocol: "http", Bind: "0.0.0.0:80"}
	l, err := a.CreateListener(context.Background(), spec)
	if err != nil || l.ID != "l1" || !reflect.DeepEqual(fc.gotSpec, spec) {
		t.Fatalf("listener: %+v %v spec=%+v", l, err, fc.gotSpec)
	}
	args := []string{"whoami"}
	res, err := a.Task(context.Background(), c2.Task{SessionID: "s1", Action: "exec", Args: args, Timeout: time.Second})
	if err != nil || res.Output != "done" || fc.gotSess != "s1" || fc.gotAct != "exec" || fc.gotTO != time.Second {
		t.Fatalf("task: %+v %v", res, err)
	}
	args[0] = "changed"
	if fc.gotArgs[0] != "whoami" {
		t.Fatal("adapter did not clone task args")
	}
	if err := a.Close(); err != nil || !fc.closed {
		t.Fatalf("close: %v closed=%v", err, fc.closed)
	}
}

func TestAdapterValidationAndErrors(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("nil client should fail")
	}
	fc := &fakeClient{}
	a, _ := New(fc)
	if _, err := a.CreateListener(context.Background(), c2.ListenerSpec{}); err == nil || !strings.Contains(err.Error(), "requires name and protocol") {
		t.Fatalf("empty spec: %v", err)
	}
	if _, err := a.Task(context.Background(), c2.Task{}); err == nil || !strings.Contains(err.Error(), "requires session_id and action") {
		t.Fatalf("empty task: %v", err)
	}
	fc.err = errors.New("boom")
	if _, err := a.ListSessions(context.Background()); err == nil || !strings.Contains(err.Error(), "sliver list sessions") {
		t.Fatalf("list error not wrapped: %v", err)
	}
	if _, err := a.CreateListener(context.Background(), c2.ListenerSpec{Name: "n", Protocol: "p"}); err == nil || !strings.Contains(err.Error(), "sliver create listener") {
		t.Fatalf("listener error not wrapped: %v", err)
	}
	if _, err := a.Task(context.Background(), c2.Task{SessionID: "s", Action: "a"}); err == nil || !strings.Contains(err.Error(), "sliver task") {
		t.Fatalf("task error not wrapped: %v", err)
	}
	var nilAdapter *Adapter
	if _, err := nilAdapter.ListSessions(context.Background()); err == nil {
		t.Fatal("nil adapter should fail")
	}
	if err := nilAdapter.Close(); err != nil {
		t.Fatalf("nil adapter close should be a no-op: %v", err)
	}
}
