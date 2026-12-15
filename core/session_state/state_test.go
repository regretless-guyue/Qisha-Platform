package sessionstate

import (
	"testing"
	"time"
)

func TestStoreRedactsByDefaultAndSupportsReuse(t *testing.T) {
	store := NewStore()
	cred, err := store.PutCredential(Credential{Kind: "password", Principal: "alice", Secret: "hunter2"})
	if err != nil {
		t.Fatalf("put credential: %v", err)
	}
	ticket, err := store.PutTicket(Ticket{Kind: "cookie", Principal: "alice", Value: "session-cookie"})
	if err != nil {
		t.Fatalf("put ticket: %v", err)
	}
	rec, err := store.PutCommand(CommandRecord{
		SessionID: "s1", Tool: "ssh", Target: "10.0.0.1", Args: []string{"id"}, Output: "uid=0",
	})
	if err != nil {
		t.Fatalf("put command: %v", err)
	}
	if rec.ArgsHash == "" || rec.OutputHash == "" {
		t.Fatalf("command hashes missing: %#v", rec)
	}

	redacted := store.Snapshot(false)
	if redacted.Credentials[0].Secret == "hunter2" || redacted.Tickets[0].Value == "session-cookie" || redacted.Commands[0].Output != "" {
		t.Fatalf("snapshot revealed secrets: %#v", redacted)
	}
	revealed := store.Snapshot(true)
	if revealed.Credentials[0].Secret != "hunter2" || revealed.Tickets[0].Value != "session-cookie" || revealed.Commands[0].Output != "uid=0" {
		t.Fatalf("reveal snapshot lost data: %#v", revealed)
	}
	if cred.ID == "" || ticket.ID == "" {
		t.Fatalf("generated IDs missing")
	}

	reused, ok := store.FindReusableCommand("s1", "ssh", "10.0.0.1", []string{"id"})
	if !ok || reused.ID != rec.ID {
		t.Fatalf("reuse lookup failed: ok=%v rec=%#v", ok, reused)
	}
	if _, ok := store.FindReusableCommand("s2", "ssh", "10.0.0.1", []string{"id"}); ok {
		t.Fatalf("reuse must be scoped by session")
	}
	if _, ok := store.FindReusableCommand("s1", "ssh", "10.0.0.1", []string{"whoami"}); ok {
		t.Fatalf("reuse must match args")
	}
}

func TestTicketExpiry(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Minute)
	old := Ticket{ExpiresAt: &past}
	fresh := Ticket{ExpiresAt: &future}
	if !old.Expired(time.Now()) {
		t.Fatalf("past ticket should be expired")
	}
	if fresh.Expired(time.Now()) {
		t.Fatalf("future ticket should not be expired")
	}
	if (Ticket{}).Expired(time.Now()) {
		t.Fatalf("ticket without expiry should stay valid")
	}
}
