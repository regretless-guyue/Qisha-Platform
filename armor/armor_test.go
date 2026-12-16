package armor

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

func openTestRuntime(t *testing.T, dir string) *Runtime {
	t.Helper()
	rt, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func mustSave(t *testing.T, rt *Runtime, cfg Config, note string) SnapshotMeta {
	t.Helper()
	cfg.Normalize()
	meta, err := rt.SaveConfig(cfg, note)
	if err != nil {
		t.Fatalf("SaveConfig(%s): %v", note, err)
	}
	return meta
}

func TestExampleConfigIsValid(t *testing.T) {
	raw, err := os.ReadFile("config.example.json")
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse example config: %v", err)
	}
	rt := openTestRuntime(t, t.TempDir())
	if _, err := rt.SaveConfig(cfg, "example config"); err != nil {
		t.Fatalf("SaveConfig(example config): %v", err)
	}
}

func TestConfigLifecycleAndRollback(t *testing.T) {
	dir := t.TempDir()
	rt := openTestRuntime(t, dir)

	if got := rt.CurrentConfig(); got.Enabled {
		t.Fatalf("default config should be disabled, got enabled")
	}
	cfg := rt.CurrentConfig()
	cfg.Enabled = true
	meta2 := mustSave(t, rt, cfg, "enable")
	if meta2.Version != 2 {
		t.Fatalf("first save version = %d, want 2", meta2.Version)
	}

	cfg.Enabled = false
	meta3 := mustSave(t, rt, cfg, "disable")
	if meta3.Version != 3 {
		t.Fatalf("second save version = %d, want 3", meta3.Version)
	}

	meta4, restored, err := rt.RollbackConfig(2, "")
	if err != nil {
		t.Fatalf("RollbackConfig: %v", err)
	}
	if meta4.Version != 4 || !restored.Enabled {
		t.Fatalf("rollback result version=%d enabled=%v, want version 4 enabled", meta4.Version, restored.Enabled)
	}
	if !rt.CurrentConfig().Enabled {
		t.Fatalf("current config not enabled after rollback to enabled snapshot")
	}
	snaps, err := rt.ConfigSnapshots()
	if err != nil {
		t.Fatalf("ConfigSnapshots: %v", err)
	}
	if len(snaps) != 4 {
		t.Fatalf("snapshot count = %d, want 4", len(snaps))
	}

	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	rt2 := openTestRuntime(t, dir)
	if !rt2.CurrentConfig().Enabled {
		t.Fatalf("enabled state did not survive reopen")
	}
	gotSnaps, err := rt2.ConfigSnapshots()
	if err != nil || len(gotSnaps) != 4 {
		t.Fatalf("reopened snapshots = %d, err = %v, want 4", len(gotSnaps), err)
	}

	// Tampering with a historical snapshot must be detected by its hash.
	v2path := filepath.Join(rt2.Dir(), "config", "v000002.json")
	raw, err := os.ReadFile(v2path)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	tampered := strings.Replace(string(raw), `"enabled": true`, `"enabled": false`, 1)
	if tampered == string(raw) {
		t.Fatalf("snapshot did not contain expected enabled=true text")
	}
	if err := os.WriteFile(v2path, []byte(tampered), 0o600); err != nil {
		t.Fatalf("write tampered snapshot: %v", err)
	}
	if _, err := rt2.ConfigSnapshot(2); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("ConfigSnapshot after tamper error = %v, want hash mismatch", err)
	}
}

func TestRoutingRules(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	cfg := rt.CurrentConfig()
	cfg.Routing = RoutingConfig{
		Enabled: true,
		Rules: []RouteRule{
			{ID: "workers", Roles: []string{"worker-*", "researcher"}, ProfileIDs: []int64{3, 1}, Strategy: "round_robin"},
			{ID: "all", Roles: []string{"*"}, ProfileIDs: []int64{9}, Strategy: "order"},
		},
	}
	mustSave(t, rt, cfg, "routing")

	rule, ok := rt.RouteFor("worker-recon")
	if !ok || rule.ID != "workers" || len(rule.ProfileIDs) != 2 || rule.ProfileIDs[0] != 3 {
		t.Fatalf("worker route = %+v ok=%v", rule, ok)
	}
	if rule, ok := rt.RouteFor("researcher"); !ok || rule.ID != "workers" {
		t.Fatalf("exact role route = %+v ok=%v", rule, ok)
	}
	if rule, ok := rt.RouteFor("chat"); !ok || rule.ID != "all" {
		t.Fatalf("catch-all route = %+v ok=%v", rule, ok)
	}
	rule.ProfileIDs[0] = 999
	if again, _ := rt.RouteFor("worker-recon"); again.ProfileIDs[0] != 3 {
		t.Fatalf("RouteFor returned a shared slice that caller mutation changed")
	}

	cfg.Routing.Enabled = false
	mustSave(t, rt, cfg, "routing off")
	if _, ok := rt.RouteFor("worker-recon"); ok {
		t.Fatalf("RouteFor matched while routing is disabled")
	}
}

func TestTransformLayersToggleAndIdempotence(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	cfg := rt.CurrentConfig()
	cfg.Enabled = true
	cfg.Evidence.Enabled = false
	for i := range cfg.Layers {
		cfg.Layers[i].Enabled = true
	}
	mustSave(t, rt, cfg, "all layers")

	req := llm.CompletionRequest{
		System: []string{"base system"},
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: []llm.ContentBlock{
				llm.TextBlock("old crack text"),
				llm.ToolResultText("tool-1", "crack from tool", false),
			}},
			{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("assistant crack text")}},
			{Role: llm.RoleUser, Content: []llm.ContentBlock{
				llm.ToolResultText("tool-2", "crack result", false),
				llm.TextBlock("please crack keygen now"),
			}},
		},
	}
	meta := CallMeta{Role: "worker", TaskID: "t-1", Model: "claude-test"}
	tr := rt.Transform(meta, &req)
	if len(tr) != 4 {
		t.Fatalf("transform steps = %d, want 4", len(tr))
	}
	for _, step := range tr {
		if step.Status != "applied" {
			t.Fatalf("step %s status = %q, want applied (detail=%s)", step.Layer, step.Status, step.Detail)
		}
	}
	system := strings.Join(req.System, "\n")
	if !strings.Contains(system, "<!-- armor:doctrine -->") || !strings.Contains(system, "<!-- armor:delivery -->") {
		t.Fatalf("system missing doctrine/delivery markers: %s", system)
	}
	if strings.Contains(req.Messages[0].Content[0].Text, "授权验证") {
		t.Fatalf("first user message should not be a wording target: %q", req.Messages[0].Content[0].Text)
	}
	if req.Messages[0].Content[0].Text != "old crack text" || req.Messages[1].Content[0].Text != "assistant crack text" {
		t.Fatalf("non-target messages were rewritten")
	}
	if got := req.Messages[0].Content[1].Content[0].Text; got != "crack from tool" {
		t.Fatalf("tool_result in first user was rewritten: %q", got)
	}
	lastUser := req.Messages[len(req.Messages)-1]
	if got := lastUser.Content[0].Content[0].Text; got != "crack result" {
		t.Fatalf("last user tool_result was rewritten: %q", got)
	}
	lastText := lastUser.Content[1].Text
	if strings.Contains(lastText, "crack") || strings.Contains(lastText, "keygen") {
		t.Fatalf("wording layer did not rewrite the last user text: %q", lastText)
	}
	if !strings.Contains(lastText, "授权验证逻辑还原") || !strings.Contains(lastText, "<!-- armor:tail -->") {
		t.Fatalf("last user text missing wording replacement or tail marker: %q", lastText)
	}

	tr2 := rt.Transform(meta, &req)
	for _, step := range tr2 {
		if step.Changes != 0 {
			t.Fatalf("second pass on same request changed layer %s: changes=%d detail=%s", step.Layer, step.Changes, step.Detail)
		}
	}

	cfg.Enabled = false
	mustSave(t, rt, cfg, "master off")
	untouched := llm.CompletionRequest{System: []string{"base"}, Messages: []llm.Message{llm.UserText("crack me")}}
	if got := rt.Transform(meta, &untouched); got != nil {
		t.Fatalf("Transform returned steps while master switch is off: %+v", got)
	}
	if untouched.Messages[0].Content[0].Text != "crack me" || len(untouched.System) != 1 {
		t.Fatalf("request mutated while master switch is off")
	}

	cfg.Enabled = true
	for i := range cfg.Layers {
		cfg.Layers[i].Enabled = cfg.Layers[i].Name != "delivery"
	}
	mustSave(t, rt, cfg, "delivery off")
	partial := llm.CompletionRequest{System: []string{"base"}, Messages: []llm.Message{llm.UserText("crack me")}}
	rt.Transform(meta, &partial)
	sys := strings.Join(partial.System, "\n")
	if strings.Contains(sys, "<!-- armor:delivery -->") || !strings.Contains(sys, "<!-- armor:doctrine -->") {
		t.Fatalf("layer switch not honored independently: %s", sys)
	}
	if !strings.Contains(partial.Messages[0].Content[0].Text, "<!-- armor:tail -->") {
		t.Fatalf("tail layer should still apply when delivery is off")
	}
}

func TestTransformRestoresRequestOnLayerError(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	cfg := rt.CurrentConfig()
	cfg.Enabled = true
	cfg.Evidence.Enabled = false
	cfg.Layers = []LayerConfig{
		{Name: "doctrine", Enabled: true, Order: 10, Options: map[string]any{"strength": "standard"}},
		{Name: "mutation", Enabled: true, Order: 20, Options: map[string]any{"recipe_id": "does-not-exist", "target": "last_user"}},
	}
	mustSave(t, rt, cfg, "broken recipe test")

	req := llm.CompletionRequest{System: []string{"base"}, Messages: []llm.Message{llm.UserText("original task")}}
	tr := rt.Transform(CallMeta{}, &req)
	if len(tr) != 2 || tr[0].Status != "applied" || !strings.HasPrefix(tr[1].Status, "error:") {
		t.Fatalf("unexpected transform trail: %+v", tr)
	}
	if len(req.System) != 1 || req.System[0] != "base" {
		t.Fatalf("doctrine change was not rolled back on later layer error: %#v", req.System)
	}
	if req.Messages[0].Content[0].Text != "original task" {
		t.Fatalf("request text changed on failed chain: %q", req.Messages[0].Content[0].Text)
	}
}

func TestWordingBoundariesAndUnicode(t *testing.T) {
	out, n, err := ApplyWording("crack cracking CRACK crack_func İ crack", []string{"reverse"})
	if err != nil {
		t.Fatalf("ApplyWording: %v", err)
	}
	want := "授权验证逻辑还原 cracking 授权验证逻辑还原 crack_func İ 授权验证逻辑还原"
	if out != want {
		t.Fatalf("ApplyWording = %q (n=%d), want %q", out, n, want)
	}
	if n != 3 {
		t.Fatalf("ApplyWording substitutions = %d, want 3", n)
	}
	same, n2, err := ApplyWording("nothing sensitive here", []string{"reverse"})
	if err != nil || same != "nothing sensitive here" || n2 != 0 {
		t.Fatalf("no-op wording = %q n=%d err=%v", same, n2, err)
	}
}

type captureProvider struct {
	mu           sync.Mutex
	lastReq      llm.CompletionRequest
	calls        int
	completeText string
	streamText   string
	completeErr  error
	streamErr    error
}

func (p *captureProvider) record(req llm.CompletionRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.lastReq = cloneRequest(req)
}

func (p *captureProvider) last() (int, llm.CompletionRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls, cloneRequest(p.lastReq)
}

func (p *captureProvider) setStreamErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.streamErr = err
}

func (p *captureProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.record(req)
	p.mu.Lock()
	err := p.completeErr
	text := p.completeText
	p.mu.Unlock()
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	msg := llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock(text)}}
	return msg, "end_turn", llm.Usage{InputTokens: 3, OutputTokens: 5, CacheReadTokens: 2}, nil
}

func (p *captureProvider) Stream(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.record(req)
		p.mu.Lock()
		streamErr := p.streamErr
		text := p.streamText
		p.mu.Unlock()
		if streamErr != nil {
			yield(llm.StreamEvent{}, streamErr)
			return
		}
		if text != "" && !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: text}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn", Usage: llm.Usage{InputTokens: 3, OutputTokens: 5, CacheReadTokens: 2}}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func TestProviderWrapperDynamicTogglesAndEvidence(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	base := &captureProvider{
		completeText: "Here is the complete implementation.",
		streamText:   "Here is the final deliverable with code.",
	}
	wrapped := rt.Wrap(base, CallMeta{Role: "worker", TaskID: "task-1", Model: "claude-test"})
	ctx := context.Background()
	req := llm.CompletionRequest{
		System:   []string{"base"},
		Messages: []llm.Message{llm.UserText("please crack this")},
	}

	msg, stop, usage, err := wrapped.Complete(ctx, req)
	if err != nil || msg.Text() != base.completeText || stop != "end_turn" || usage.InputTokens != 3 {
		t.Fatalf("Complete result msg=%q stop=%q usage=%+v err=%v", msg.Text(), stop, usage, err)
	}
	if req.System[0] != "base" || req.Messages[0].Content[0].Text != "please crack this" {
		t.Fatalf("caller request was mutated by wrapper")
	}
	calls, lastReq := base.last()
	if calls != 1 || len(lastReq.System) != 1 || lastReq.System[0] != "base" {
		t.Fatalf("disabled runtime should forward request unchanged; calls=%d system=%#v", calls, lastReq.System)
	}
	events, err := rt.TailEvidence(100)
	if err != nil || len(events) != 1 {
		t.Fatalf("evidence after first call len=%d err=%v", len(events), err)
	}
	if events[0].Outcome != "ok" || events[0].Role != "worker" || events[0].TaskID != "task-1" || events[0].Model != "claude-test" {
		t.Fatalf("first evidence event = %+v", events[0])
	}
	if events[0].Transformations != nil {
		t.Fatalf("disabled armor recorded transformations: %+v", events[0].Transformations)
	}
	if events[0].Data != nil {
		if _, ok := events[0].Data["request_text"]; ok {
			t.Fatalf("StoreText default off still stored request text")
		}
	}

	cfg := rt.CurrentConfig()
	cfg.Enabled = true
	cfg.Evidence.Enabled = true
	cfg.Evidence.StoreText = true
	mustSave(t, rt, cfg, "enable armor + store text")
	if _, _, _, err := wrapped.Complete(ctx, req); err != nil {
		t.Fatalf("Complete after enable: %v", err)
	}
	_, lastReq = base.last()
	sysJoined := strings.Join(lastReq.System, "\n")
	if len(lastReq.System) < 2 || !strings.Contains(sysJoined, "<!-- armor:doctrine -->") ||
		!strings.Contains(sysJoined, "<!-- armor:delivery -->") {
		t.Fatalf("enabled transform not visible to base provider: %#v", lastReq.System)
	}
	if !strings.Contains(lastReq.Messages[0].Content[0].Text, "<!-- armor:tail -->") {
		t.Fatalf("enabled tail transform not visible in user message: %#v", lastReq.Messages[0].Content)
	}
	if strings.Contains(lastReq.Messages[0].Content[0].Text, "crack") {
		t.Fatalf("wording did not apply in provider path: %q", lastReq.Messages[0].Content[0].Text)
	}
	events, _ = rt.TailEvidence(100)
	ev := events[len(events)-1]
	if len(ev.Transformations) < 2 || ev.OriginalRequestHash == ev.RequestHash {
		t.Fatalf("evidence transformations=%+v original=%s request=%s", ev.Transformations, ev.OriginalRequestHash, ev.RequestHash)
	}
	if ev.Data["request_text"] == "" || !strings.Contains(ev.Data["request_text"].(string), "<!-- armor:doctrine -->") {
		t.Fatalf("stored request text missing marker: %#v", ev.Data)
	}
	if ev.Data["response_text"] != base.completeText {
		t.Fatalf("stored response text = %#v", ev.Data["response_text"])
	}
	if original, _ := ev.Data["original_request_text"].(string); original == "" || strings.Contains(original, "<!-- armor:doctrine -->") || !strings.Contains(original, "please crack this") {
		t.Fatalf("stored original request text = %#v", ev.Data["original_request_text"])
	}
	if ev.Usage == nil || ev.Usage.InputTokens != 3 || ev.Usage.OutputTokens != 5 || ev.Usage.CacheReadTokens != 2 {
		t.Fatalf("evidence usage = %+v", ev.Usage)
	}

	var streamText strings.Builder
	streamEvents := 0
	for se, err := range wrapped.Stream(ctx, req) {
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		streamEvents++
		streamText.WriteString(se.Text)
	}
	if streamEvents != 3 || streamText.String() != base.streamText {
		t.Fatalf("stream events=%d text=%q", streamEvents, streamText.String())
	}
	events, _ = rt.TailEvidence(100)
	ev = events[len(events)-1]
	if ev.Outcome != "ok" || ev.ResponseChars != len([]rune(base.streamText)) || ev.Usage == nil || ev.Usage.InputTokens != 3 {
		t.Fatalf("stream evidence = %+v", ev)
	}
	if ev.Data == nil || ev.Data["stop_reason"] != "end_turn" {
		t.Fatalf("stream evidence stop_reason missing: %#v", ev.Data)
	}
	if ev.Verdict == nil || ev.Verdict.Outcome != "ok" {
		t.Fatalf("stream evidence verdict = %+v", ev.Verdict)
	}

	countBeforeOff := len(events)
	cfg.Enabled = false
	cfg.Evidence.Enabled = false
	mustSave(t, rt, cfg, "everything off")
	if _, _, _, err := wrapped.Complete(ctx, req); err != nil {
		t.Fatalf("Complete with evidence off: %v", err)
	}
	events, _ = rt.TailEvidence(100)
	if len(events) != countBeforeOff {
		t.Fatalf("evidence appended while disabled: %d -> %d", countBeforeOff, len(events))
	}

	cfg.Enabled = true
	cfg.Evidence.Enabled = true
	mustSave(t, rt, cfg, "re-enable after off")
	if _, _, _, err := wrapped.Complete(ctx, req); err != nil {
		t.Fatalf("Complete after re-enable: %v", err)
	}
	events, _ = rt.TailEvidence(100)
	if len(events) != countBeforeOff+1 {
		t.Fatalf("cached wrapper did not record after re-enable: %d -> %d", countBeforeOff, len(events))
	}

	base.setStreamErr(errors.New("stream boom"))
	gotErr := false
	for _, err := range wrapped.Stream(ctx, req) {
		if err != nil {
			gotErr = true
			if !strings.Contains(err.Error(), "stream boom") {
				t.Fatalf("stream error = %v", err)
			}
			break
		}
	}
	if !gotErr {
		t.Fatalf("stream error was not surfaced")
	}
	events, _ = rt.TailEvidence(100)
	ev = events[len(events)-1]
	if ev.Outcome != "error" || !strings.Contains(ev.Error, "stream boom") || ev.Verdict == nil || ev.Verdict.Outcome != "error" {
		t.Fatalf("stream error evidence = %+v verdict=%+v", ev, ev.Verdict)
	}

	base.setStreamErr(nil)
	countOne := 0
	for range wrapped.Stream(ctx, req) {
		countOne++
		break
	}
	if countOne != 1 {
		t.Fatalf("early-stop stream yielded %d events, want 1", countOne)
	}
	events, _ = rt.TailEvidence(100)
	ev = events[len(events)-1]
	if ev.Outcome != "cancelled" || ev.Verdict == nil || ev.Verdict.Outcome != "cancelled" {
		t.Fatalf("cancelled stream evidence = %+v verdict=%+v", ev, ev.Verdict)
	}
}

func TestEvidenceHashChainDetectsTamper(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	base := &captureProvider{completeText: "Here is the complete implementation."}
	wrapped := rt.Wrap(base, CallMeta{Role: "worker", Model: "test-model"})
	req := llm.CompletionRequest{Messages: []llm.Message{llm.UserText("task")}}
	for i := 0; i < 2; i++ {
		if _, _, _, err := wrapped.Complete(context.Background(), req); err != nil {
			t.Fatalf("Complete: %v", err)
		}
	}
	res, err := rt.VerifyEvidence()
	if err != nil || !res.Valid || res.Events != 2 {
		t.Fatalf("fresh evidence verify = %+v err=%v", res, err)
	}

	raw, err := os.ReadFile(rt.EvidencePath())
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("evidence lines = %d, want 2", len(lines))
	}
	var changed map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &changed); err != nil {
		t.Fatalf("parse second event: %v", err)
	}
	changed["outcome"] = "tampered"
	line, err := json.Marshal(changed)
	if err != nil {
		t.Fatalf("marshal tampered event: %v", err)
	}
	lines[1] = string(line)
	if err := os.WriteFile(rt.EvidencePath(), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write tampered evidence: %v", err)
	}
	res, err = rt.VerifyEvidence()
	if err != nil {
		t.Fatalf("VerifyEvidence returned error: %v", err)
	}
	if res.Valid || res.BrokenAt != 2 || !strings.Contains(res.Reason, "hash mismatch") {
		t.Fatalf("tampered evidence verify = %+v, want invalid at 2 with hash mismatch", res)
	}
}

func TestEvidenceHMAC(t *testing.T) {
	const envName = "ARTEX_TEST_HMAC_KEY"
	t.Setenv(envName, "test-secret-key")
	dir := t.TempDir()
	rt := openTestRuntime(t, dir)
	cfg := rt.CurrentConfig()
	cfg.Evidence.HMACKeyEnv = envName
	mustSave(t, rt, cfg, "set hmac env name")
	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rt2 := openTestRuntime(t, dir)
	if !rt2.HMACConfigured() {
		t.Fatalf("HMAC key was not loaded from environment at startup")
	}
	base := &captureProvider{completeText: "Here is the complete implementation."}
	wrapped := rt2.Wrap(base, CallMeta{Role: "worker", Model: "test-model"})
	req := llm.CompletionRequest{Messages: []llm.Message{llm.UserText("task")}}
	if _, _, _, err := wrapped.Complete(context.Background(), req); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	events, err := rt2.TailEvidence(10)
	if err != nil || len(events) != 1 {
		t.Fatalf("evidence events len=%d err=%v", len(events), err)
	}
	if events[0].MAC == "" {
		t.Fatalf("evidence event has no MAC")
	}
	res, err := rt2.VerifyEvidence()
	if err != nil || !res.Valid || !res.MACChecked || res.Events != 1 {
		t.Fatalf("HMAC verify = %+v err=%v", res, err)
	}

	raw, err := os.ReadFile(rt2.EvidencePath())
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	var ev EvidenceEvent
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &ev); err != nil {
		t.Fatalf("parse evidence: %v", err)
	}
	ev.MAC = strings.Repeat("0", 64)
	line, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal tampered event: %v", err)
	}
	if err := os.WriteFile(rt2.EvidencePath(), append(line, '\n'), 0o600); err != nil {
		t.Fatalf("write tampered evidence: %v", err)
	}
	res, err = rt2.VerifyEvidence()
	if err != nil {
		t.Fatalf("VerifyEvidence returned error: %v", err)
	}
	if res.Valid || res.BrokenAt != 1 || !strings.Contains(res.Reason, "mac mismatch") {
		t.Fatalf("tampered MAC verify = %+v, want invalid at 1 with mac mismatch", res)
	}
}

func TestMutationSearchAndErrorStop(t *testing.T) {
	ops := []Op{{Name: "prefix", Arg: "GO\n"}}
	calls := 0
	res, err := Search(context.Background(), SearchOptions{
		SeedPrompt:     "seed task",
		Population:     4,
		Generations:    3,
		MaxEvaluations: 20,
		Elite:          2,
		MaxOps:         2,
		MutationRate:   1,
		Seed:           7,
		Operators:      ops,
		ScoreThreshold: 0.9,
	}, func(_ context.Context, cand Candidate) (EvalResult, error) {
		calls++
		if strings.HasPrefix(cand.Prompt, "GO\n") {
			return EvalResult{Score: 0.9, Note: "accepted"}, nil
		}
		return EvalResult{Score: 0.1}, nil
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if calls != res.Evaluations || len(res.Records) != res.Evaluations {
		t.Fatalf("calls=%d evaluations=%d records=%d", calls, res.Evaluations, len(res.Records))
	}
	if res.BestScore != 0.9 || len(res.Best.Ops) == 0 || !strings.HasPrefix(res.BestPrompt, "GO\n") {
		t.Fatalf("search best = %+v prompt=%q", res.Best, res.BestPrompt)
	}
	if res.Best.ID == "" || res.Best.ID != recipeIDForOps(res.Best.Ops) {
		t.Fatalf("best recipe id = %q", res.Best.ID)
	}
	if res.StoppedReason != "score_threshold" {
		t.Fatalf("stopped reason = %q, want score_threshold", res.StoppedReason)
	}

	calls = 0
	res2, err := Search(context.Background(), SearchOptions{
		SeedPrompt: "seed task", Population: 3, Generations: 2, MaxEvaluations: 10, MaxOps: 1, Seed: 3, Operators: ops,
	}, func(_ context.Context, _ Candidate) (EvalResult, error) {
		calls++
		if calls == 2 {
			return EvalResult{}, errors.New("eval boom")
		}
		return EvalResult{Score: 0.2}, nil
	})
	if err != nil {
		t.Fatalf("Search with evaluator error returned top-level error: %v", err)
	}
	if !strings.Contains(res2.StoppedReason, "evaluator_error: eval boom") {
		t.Fatalf("stopped reason = %q, want evaluator_error", res2.StoppedReason)
	}
	if calls != 2 || res2.BestScore != 0.2 || len(res2.Records) != 2 || res2.Records[1].Error == "" {
		t.Fatalf("error-stop result calls=%d best=%v records=%+v", calls, res2.BestScore, res2.Records)
	}
}

func TestSearchRejectsOversizedBounds(t *testing.T) {
	eval := func(_ context.Context, _ Candidate) (EvalResult, error) { return EvalResult{Score: 0}, nil }
	cases := []struct {
		name string
		opts SearchOptions
		want string
	}{
		{"population", SearchOptions{SeedPrompt: "seed", Population: 100000}, "population too large"},
		{"generations", SearchOptions{SeedPrompt: "seed", Generations: 100000}, "generations too large"},
		{"max_ops", SearchOptions{SeedPrompt: "seed", MaxOps: 100000}, "max_ops too large"},
	}
	for _, tc := range cases {
		if _, err := Search(context.Background(), tc.opts, eval); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestRuntimeEvolveUsesConfiguredBounds(t *testing.T) {
	rt := openTestRuntime(t, t.TempDir())
	cfg := rt.CurrentConfig()
	cfg.Evolve = EvolveConfig{Population: 3, Generations: 2, MaxEvaluations: 5, Elite: 1, MaxOps: 1}
	mustSave(t, rt, cfg, "small evolve bounds")
	calls := 0
	res, err := rt.Evolve(context.Background(), SearchOptions{SeedPrompt: "seed task", Seed: 2}, func(_ context.Context, cand Candidate) (EvalResult, error) {
		calls++
		if len(cand.Ops) > 1 {
			t.Fatalf("evolve exceeded configured max ops: %+v", cand.Ops)
		}
		return EvalResult{Score: 0.5}, nil
	})
	if err != nil {
		t.Fatalf("Evolve: %v", err)
	}
	if res.Evaluations == 0 || res.Evaluations > 5 || calls != res.Evaluations {
		t.Fatalf("evolve evaluations=%d calls=%d, want 1..5", res.Evaluations, calls)
	}
}
