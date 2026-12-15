package lateral

import (
	"context"
	"testing"
	"time"

	"github.com/Autumn-27/artex/core/execution"
	sessionstate "github.com/Autumn-27/artex/core/session_state"
)

type fakeBackend struct {
	calls    int
	lastCred *sessionstate.Credential
	lastTick *sessionstate.Ticket
}

func (f *fakeBackend) Descriptor() Descriptor {
	return Descriptor{Name: "fake", Capabilities: []string{"exec"}}
}

func (f *fakeBackend) Execute(_ context.Context, req Request, cred *sessionstate.Credential, tick *sessionstate.Ticket) (Result, error) {
	f.calls++
	f.lastCred = cred
	f.lastTick = tick
	return Result{Output: "ran:" + req.Tool, ExitCode: 0}, nil
}

func TestCoordinatorPassesSessionStateAndReusesOutput(t *testing.T) {
	store := sessionstate.NewStore()
	cred, _ := store.PutCredential(sessionstate.Credential{Kind: "password", Principal: "bob", Secret: "pw", Target: "10.0.0.5"})
	tick, _ := store.PutTicket(sessionstate.Ticket{Kind: "cookie", Principal: "bob", Value: "cookie", Target: "10.0.0.5"})
	coord, err := NewCoordinator(store)
	if err != nil {
		t.Fatalf("coordinator: %v", err)
	}
	backend := &fakeBackend{}
	if err := coord.Register(backend); err != nil {
		t.Fatalf("register: %v", err)
	}
	req := Request{
		Backend: "fake", SessionID: "s1", Tool: "whoami", Target: "10.0.0.5",
		Args: []string{"whoami"}, Risk: execution.RiskLow, CredentialID: cred.ID, TicketID: tick.ID, ReuseOutput: true,
	}
	first, err := coord.Reuse(context.Background(), req)
	if err != nil {
		t.Fatalf("first reuse: %v", err)
	}
	if backend.calls != 1 || backend.lastCred == nil || backend.lastCred.Secret != "pw" || backend.lastTick == nil || backend.lastTick.Value != "cookie" {
		t.Fatalf("backend not called with session state: calls=%d", backend.calls)
	}
	if first.Output != "ran:whoami" {
		t.Fatalf("output = %q", first.Output)
	}
	second, err := coord.Reuse(context.Background(), req)
	if err != nil {
		t.Fatalf("second reuse: %v", err)
	}
	if backend.calls != 1 {
		t.Fatalf("cached reuse executed backend again: calls=%d", backend.calls)
	}
	if second.ID != first.ID {
		t.Fatalf("cached record mismatch: %q vs %q", second.ID, first.ID)
	}

	wrongTarget := req
	wrongTarget.Target = "10.0.0.6"
	wrongTarget.ReuseOutput = false
	if _, err := coord.Reuse(context.Background(), wrongTarget); err == nil {
		t.Fatalf("credential bound to another target should be rejected")
	}
	expired := time.Now().Add(-time.Minute)
	old, _ := store.PutTicket(sessionstate.Ticket{Kind: "cookie", Principal: "bob", Value: "old", ExpiresAt: &expired})
	expiredReq := req
	expiredReq.ReuseOutput = false
	expiredReq.TicketID = old.ID
	if _, err := coord.Reuse(context.Background(), expiredReq); err == nil {
		t.Fatalf("expired ticket should be rejected")
	}
}
