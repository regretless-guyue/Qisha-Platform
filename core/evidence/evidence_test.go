package evidence

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
)

func TestNormalizeDowngradesUnprovenHighRisk(t *testing.T) {
	r := Record{Module: "recon", Target: "app.local", Action: "scan", EvidenceLevel: "l3", SessionID: "s1", Status: "confirmed"}
	got := r.Normalize(true)
	if got.Status != StatusUnverified {
		t.Fatalf("status = %q, want unverified", got.Status)
	}
	proven := r
	proven.PocRef = "poc:demo-1"
	if proven = proven.Normalize(true); proven.Status != StatusConfirmed {
		t.Fatalf("with poc_ref status = %q, want confirmed", got.Status)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	low := r.Normalize(false)
	if low.Status != StatusConfirmed {
		t.Fatalf("low risk status = %q", low.Status)
	}
}

func TestBusFanOutAndHistory(t *testing.T) {
	bus := NewBus(2)
	ch, unsub := bus.Subscribe(1)
	defer unsub()
	if got := bus.Publish(context.Background(), Record{Module: "defense", Target: "t", Action: "a", SessionID: "s", Status: "unverified"}); got != 1 {
		t.Fatalf("published = %d", got)
	}
	if rec := <-ch; rec.Module != "defense" {
		t.Fatalf("record = %+v", rec)
	}
	bus.Publish(context.Background(), Record{Module: "defense", Target: "t", Action: "b", SessionID: "s", Status: "unverified"})
	bus.Publish(context.Background(), Record{Module: "defense", Target: "t", Action: "c", SessionID: "s", Status: "unverified"})
	if h := bus.History(); len(h) != 2 || h[1].Action != "c" {
		t.Fatalf("history = %+v", h)
	}
}

func TestExecutionRecorderProjectsEvents(t *testing.T) {
	next := execution.NewMemoryRecorder()
	bus := NewBus(10)
	rec := NewExecutionRecorder(next, bus)
	ev := execution.Event{ID: "e1", Type: "execution.completed", Tool: "nmap", Target: "host", Risk: execution.RiskLow, ExitCode: 0, OutputHash: "abc"}
	if err := rec.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	h := bus.History()
	if len(h) != 1 || h[0].Module != ModuleRecon || h[0].Status != StatusConfirmed || h[0].EvidenceLevel != LevelL2 {
		t.Fatalf("evidence = %+v", h)
	}
	high := execution.Event{Type: "execution.completed", Tool: "c2.task", Target: "host", Risk: execution.RiskHigh, SessionID: "s", ExitCode: 0}
	if got := FromExecutionEvent(high); got.Module != ModuleC2 || got.Status != StatusUnverified {
		t.Fatalf("high risk evidence = %+v", got)
	}
	if len(next.Events()) != 1 {
		t.Fatalf("next recorder events = %d", len(next.Events()))
	}
}

func TestJSONLStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "evidence.jsonl")
	store := &JSONLStore{Path: path}
	record := Record{Module: "exec", Target: "t", Action: "a", EvidenceLevel: "L1", SessionID: "s", Status: "confirmed"}
	if err := store.Append(record); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(record); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, b := range data {
		if b == '\n' {
			lines++
		}
	}
	if lines != 2 {
		t.Fatalf("lines = %d, data=%s", lines, data)
	}
}
