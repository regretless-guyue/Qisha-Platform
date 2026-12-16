package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

func TestQishaRuntimeRegistersNativeTools(t *testing.T) {
	rt, err := newQishaRuntime(t.TempDir())
	if err != nil {
		t.Fatalf("newQishaRuntime: %v", err)
	}
	defer closeQishaRuntime(rt)
	want := []string{
		"native_dns_lookup", "native_tcp_scan", "native_http_probe",
		"native_tls_inspect", "native_whois", "native_jwt_inspect",
	}
	for _, name := range want {
		tool, ok := rt.tools.Get(name)
		if !ok {
			t.Fatalf("native tool %s was not registered", name)
		}
		if tool.Command.Executable != nativeExecutable {
			t.Fatalf("%s executable = %q", name, tool.Command.Executable)
		}
		if !tool.Featured || tool.Module != "Qisha Native" {
			t.Fatalf("%s metadata = featured:%v module:%q", name, tool.Featured, tool.Module)
		}
	}
}

func TestQishaToolAvailability(t *testing.T) {
	native := qishaToolAvailability(mcpbridge.Tool{Command: mcpbridge.CommandTemplate{Executable: nativeExecutable}})
	if !native.Available || native.Backend != "native" || native.Availability != "builtin" {
		t.Fatalf("unexpected native availability: %+v", native)
	}
	c2 := qishaToolAvailability(mcpbridge.Tool{Command: mcpbridge.CommandTemplate{Executable: "c2.task"}})
	if !c2.Available || c2.Backend != "c2" {
		t.Fatalf("unexpected c2 availability: %+v", c2)
	}
	missing := qishaToolAvailability(mcpbridge.Tool{Command: mcpbridge.CommandTemplate{Executable: "qisha-definitely-missing-binary-xyz"}})
	if missing.Available || missing.Availability != "missing" || missing.Backend != "local" {
		t.Fatalf("unexpected missing availability: %+v", missing)
	}
}

func TestParseNativeOptions(t *testing.T) {
	got := parseNativeOptions([]string{"--ports=80,443", "--timeout", "5s", "--banner", "value"})
	if got["ports"] != "80,443" || got["timeout"] != "5s" || got["banner"] != "value" {
		t.Fatalf("unexpected options: %#v", got)
	}
	got = parseNativeOptions([]string{"--banner", "--insecure"})
	if got["banner"] != "true" || got["insecure"] != "true" {
		t.Fatalf("flag-only options should be true: %#v", got)
	}
}

func TestNativeJWTInspectOffline(t *testing.T) {
	enc := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	token := enc(map[string]any{"alg": "none", "typ": "JWT"}) + "." +
		enc(map[string]any{"sub": "alice", "exp": 1}) + "."
	ex := nativeExecutor{}
	res, err := ex.Execute(context.Background(), execution.Request{
		TaskID: "t1", Actor: "tester", Tool: nativeExecutable, Target: token,
		Args: []string{"native_jwt_inspect", token}, Risk: execution.RiskLow,
		Metadata: map[string]string{"mcp_tool": "native_jwt_inspect"},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("native executor result: %+v err=%v", res, err)
	}
	var parsed struct {
		Algorithm string         `json:"algorithm"`
		Header    map[string]any `json:"header"`
		Payload   map[string]any `json:"payload"`
		Flags     []string       `json:"flags"`
	}
	if err := json.Unmarshal([]byte(res.Output), &parsed); err != nil {
		t.Fatalf("parse output: %v (%s)", err, res.Output)
	}
	joined := strings.Join(parsed.Flags, " | ")
	for _, want := range []string{"alg=none", "empty signature", "expired"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("flags missing %q: %s", want, joined)
		}
	}
	if parsed.Algorithm != "none" || parsed.Payload["sub"] != "alice" {
		t.Fatalf("unexpected parsed token: %+v", parsed)
	}
}

func TestNativeHTTPProbeAgainstLocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Test", "qisha")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><head><title>Qisha Test</title></head><body>ok</body></html>"))
	}))
	defer srv.Close()
	out, err := runNativeTool(context.Background(), "native_http_probe", srv.URL, []string{"--timeout=5s"})
	if err != nil {
		t.Fatalf("native_http_probe: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("parse probe output: %v (%s)", err, out)
	}
	if parsed["status"] != float64(200) || parsed["title"] != "Qisha Test" {
		t.Fatalf("unexpected probe output: %s", out)
	}
}

func TestNativeExecutorUnknownToolIsResultError(t *testing.T) {
	ex := nativeExecutor{}
	res, err := ex.Execute(context.Background(), execution.Request{
		TaskID: "t1", Actor: "tester", Tool: nativeExecutable, Target: "example.local",
		Args: []string{"native_does_not_exist", "example.local"}, Risk: execution.RiskLow,
		Metadata: map[string]string{"mcp_tool": "native_does_not_exist"},
	})
	if err != nil {
		t.Fatalf("unknown tool should be returned as a result, got err: %v", err)
	}
	if res.ExitCode == 0 || !strings.Contains(res.Output, "unknown native tool") {
		t.Fatalf("unexpected result: %+v", res)
	}
}
