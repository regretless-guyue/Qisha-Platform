package linux_mesh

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
	nodes   []c2.Session
	relay   c2.Listener
	result  c2.TaskResult
	err     error
	closed  bool
	gotArgs []string
	gotSess string
	gotAct  string
	gotTO   time.Duration
}

func (f *fakeClient) ListNodes(context.Context) ([]c2.Session, error) { return f.nodes, f.err }
func (f *fakeClient) CreateRelay(context.Context, c2.ListenerSpec) (c2.Listener, error) {
	return f.relay, f.err
}
func (f *fakeClient) Dispatch(_ context.Context, nodeID, action string, args []string, timeout time.Duration) (c2.TaskResult, error) {
	f.gotSess, f.gotAct, f.gotArgs, f.gotTO = nodeID, action, args, timeout
	return f.result, f.err
}
func (f *fakeClient) Close() error { f.closed = true; return f.err }

func TestLinuxMeshAdapter(t *testing.T) {
	fc := &fakeClient{nodes: []c2.Session{{ID: "n1"}}, relay: c2.Listener{ID: "r1"}, result: c2.TaskResult{Output: "ok"}}
	a, err := New(fc)
	if err != nil || a.Name() != "linux-mesh" {
		t.Fatalf("new: %v", err)
	}
	if !reflect.DeepEqual(a.Capabilities(), []string{"sessions", "relays", "chain", "command", "linux"}) {
		t.Fatal("capabilities changed")
	}
	if ss, err := a.ListSessions(context.Background()); err != nil || len(ss) != 1 {
		t.Fatalf("list: %v", err)
	}
	if l, err := a.CreateListener(context.Background(), c2.ListenerSpec{Name: "relay", Protocol: "tcp"}); err != nil || l.ID != "r1" {
		t.Fatalf("relay: %v", err)
	}
	args := []string{"uname"}
	if _, err := a.Task(context.Background(), c2.Task{SessionID: "n1", Action: "exec", Args: args, Timeout: time.Second}); err != nil {
		t.Fatalf("task: %v", err)
	}
	args[0] = "changed"
	if fc.gotSess != "n1" || fc.gotAct != "exec" || fc.gotArgs[0] != "uname" || fc.gotTO != time.Second {
		t.Fatalf("bad dispatch: %+v", fc)
	}
	if err := a.Close(); err != nil || !fc.closed {
		t.Fatalf("close: %v", err)
	}
}

func TestLinuxMeshErrors(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("nil client should fail")
	}
	fc := &fakeClient{err: errors.New("down")}
	a, _ := New(fc)
	if _, err := a.CreateListener(context.Background(), c2.ListenerSpec{Name: "n", Protocol: "p"}); err == nil || !strings.Contains(err.Error(), "linux mesh create relay") {
		t.Fatalf("relay error: %v", err)
	}
	if _, err := a.Task(context.Background(), c2.Task{SessionID: "s", Action: "a"}); err == nil || !strings.Contains(err.Error(), "linux mesh task") {
		t.Fatalf("task error: %v", err)
	}
	if _, err := a.ListSessions(context.Background()); err == nil || !strings.Contains(err.Error(), "linux mesh list nodes") {
		t.Fatalf("list error: %v", err)
	}
	var nilAdapter *Adapter
	if _, err := nilAdapter.CreateListener(context.Background(), c2.ListenerSpec{Name: "n", Protocol: "p"}); err == nil {
		t.Fatal("nil adapter should fail")
	}
}
