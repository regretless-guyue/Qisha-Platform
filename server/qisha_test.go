package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
)

func newTestQishaServer(t *testing.T) (*Server, *qishaRuntime, http.Handler) {
	t.Helper()
	rt, err := newQishaRuntime(t.TempDir())
	if err != nil {
		t.Fatalf("new qisha runtime: %v", err)
	}
	t.Cleanup(func() {
		if rec, ok := rt.recorder.(*execution.FileRecorder); ok {
			_ = rec.Close()
		}
	})
	s := &Server{qisha: rt}
	mux := http.NewServeMux()
	s.registerQishaRoutes(mux)
	return s, rt, mux
}

func TestQishaStatusAndToolsRoutes(t *testing.T) {
	_, _, mux := newTestQishaServer(t)
	for _, path := range []string{"/api/qisha/status", "/api/qisha/tools", "/api/qisha/evidence", "/api/qisha/session", "/api/qisha/graph", "/api/qisha/defense/alerts"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
		}
		if !json.Valid(rec.Body.Bytes()) {
			t.Fatalf("GET %s returned invalid JSON", path)
		}
	}
}

func TestQishaMCPDryRunEvidenceAndNoSessionCommand(t *testing.T) {
	_, rt, mux := newTestQishaServer(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nmap_scan","arguments":{"target":"example.local"},"task_id":"task-1","actor":"tester","dry_run":true}}`
	req := httptest.NewRequest(http.MethodPost, "/api/qisha/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcp = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode mcp response: %v (%s)", err, rec.Body.String())
	}
	if resp.Error != nil || resp.Result.IsError {
		t.Fatalf("dry-run should succeed: %s", rec.Body.String())
	}
	events, total, err := rt.readEvidence(10)
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	if total != 2 || len(events) != 2 {
		t.Fatalf("evidence total=%d events=%d, want 2", total, len(events))
	}
	if events[0].Type != "execution.requested" || events[1].Type != "execution.dry_run" || !events[1].DryRun {
		t.Fatalf("unexpected evidence: %#v", events)
	}
	snapshot := rt.session.Snapshot(false)
	if len(snapshot.Commands) != 0 {
		t.Fatalf("dry-run should not create session command records: %#v", snapshot.Commands)
	}
}

func TestQishaMCPRejectsOversizedBody(t *testing.T) {
	_, _, mux := newTestQishaServer(t)
	body := bytes.Repeat([]byte(" "), 1<<20+1)
	req := httptest.NewRequest(http.MethodPost, "/api/qisha/mcp", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized mcp body = %d, want 413", rec.Code)
	}
}
