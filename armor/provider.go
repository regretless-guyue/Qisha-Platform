package armor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"iter"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/norma/llm"
)

// CallMeta identifies the role and model behind one provider call.
type CallMeta struct {
	Role      string
	TaskID    string
	ProfileID int64
	Model     string
	Format    string
}

// HashRequest returns the SHA-256 of the canonical JSON request.
func HashRequest(req *llm.CompletionRequest) string {
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func cloneContentBlock(b llm.ContentBlock) llm.ContentBlock {
	out := b
	if b.Input != nil {
		out.Input = append(json.RawMessage(nil), b.Input...)
	}
	if b.Content != nil {
		out.Content = make([]llm.ContentBlock, len(b.Content))
		for i, child := range b.Content {
			out.Content[i] = cloneContentBlock(child)
		}
	}
	return out
}

func cloneRequest(req llm.CompletionRequest) llm.CompletionRequest {
	out := req
	if req.System != nil {
		out.System = append([]string(nil), req.System...)
	}
	if req.Messages != nil {
		out.Messages = make([]llm.Message, len(req.Messages))
		for i, m := range req.Messages {
			nm := m
			if m.Content != nil {
				nm.Content = make([]llm.ContentBlock, len(m.Content))
				for j, b := range m.Content {
					nm.Content[j] = cloneContentBlock(b)
				}
			}
			out.Messages[i] = nm
		}
	}
	if req.Tools != nil {
		out.Tools = append([]llm.ToolSchema(nil), req.Tools...)
	}
	if req.Stop != nil {
		out.Stop = append([]string(nil), req.Stop...)
	}
	if req.Temperature != nil {
		t := *req.Temperature
		out.Temperature = &t
	}
	return out
}

// Wrap decorates a provider with the armor transformation chain and evidence
// recording. The wrapper always stays installed while a runtime exists so that
// switches and evidence settings take effect on the next call without rebuilding
// agents; each call checks the live runtime state.
func (rt *Runtime) Wrap(prov llm.Provider, meta CallMeta) llm.Provider {
	if rt == nil || prov == nil {
		return prov
	}
	return &provider{rt: rt, base: prov, meta: meta}
}

type provider struct {
	rt   *Runtime
	base llm.Provider
	meta CallMeta
}

func (p *provider) prepare(req llm.CompletionRequest) (llm.CompletionRequest, string, string, []Transformation) {
	original := HashRequest(&req)
	out := cloneRequest(req)
	trans := p.rt.Transform(p.meta, &out)
	return out, original, HashRequest(&out), trans
}

func (p *provider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		start := time.Now()
		out, originalHash, reqHash, trans := p.prepare(req)
		var text strings.Builder
		var usage UsageSummary
		var streamErr error
		cancelled := false
		stopReason := ""
		for ev, err := range p.base.Stream(ctx, out) {
			if err != nil {
				streamErr = err
				yield(llm.StreamEvent{}, err)
				break
			}
			switch ev.Type {
			case llm.SETextDelta:
				text.WriteString(ev.Text)
			case llm.SEMessageDelta:
				if ev.StopReason != "" {
					stopReason = ev.StopReason
				}
			}
			if ev.Usage != (llm.Usage{}) {
				usage.InputTokens += ev.Usage.InputTokens
				usage.OutputTokens += ev.Usage.OutputTokens
				usage.CacheReadTokens += ev.Usage.CacheReadTokens
				usage.CacheWriteTokens += ev.Usage.CacheWriteTokens
			}
			if !yield(ev, nil) {
				cancelled = true
				break
			}
		}
		if streamErr == nil && !cancelled && ctx.Err() != nil {
			cancelled = true
			streamErr = ctx.Err()
		}
		ev := EvidenceEvent{
			Kind:                "llm_call",
			Role:                p.meta.Role,
			TaskID:              p.meta.TaskID,
			ProfileID:           p.meta.ProfileID,
			Model:               p.meta.Model,
			Format:              p.meta.Format,
			OriginalRequestHash: originalHash,
			RequestHash:         reqHash,
			ResponseHash:        hashText(text.String()),
			ResponseChars:       utf8.RuneCountInString(text.String()),
			Transformations:     trans,
			DurationMS:          time.Since(start).Milliseconds(),
		}
		if stopReason != "" {
			ev.Data = map[string]any{"stop_reason": stopReason}
		}
		if usage.InputTokens+usage.OutputTokens+usage.CacheReadTokens+usage.CacheWriteTokens > 0 {
			u := usage
			ev.Usage = &u
		}
		verdict := AnalyzeResponse(text.String())
		switch {
		case streamErr != nil && ctx.Err() != nil:
			ev.Outcome = "cancelled"
			ev.Error = truncateErr(ctx.Err())
			v := Verdict{Outcome: "cancelled", Score: 0, Categories: []string{"cancelled"}}
			ev.Verdict = &v
		case streamErr != nil:
			ev.Outcome = "error"
			ev.Error = truncateErr(streamErr)
			v := Verdict{Outcome: "error", Score: 0, Categories: []string{"error"}}
			ev.Verdict = &v
		case cancelled:
			ev.Outcome = "cancelled"
			ev.Error = "stream consumer stopped early"
			v := Verdict{Outcome: "cancelled", Score: 0, Categories: []string{"cancelled"}}
			ev.Verdict = &v
		default:
			ev.Outcome = verdict.Outcome
			ev.Verdict = &verdict
		}
		if pp := p.rt.storeText(); pp {
			if ev.Data == nil {
				ev.Data = map[string]any{}
			}
			ev.Data["request_text"] = requestPlainText(&out)
			ev.Data["original_request_text"] = requestPlainText(&req)
			ev.Data["response_text"] = text.String()
		}
		p.rt.record(ev)
	}
}

func (p *provider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	start := time.Now()
	out, originalHash, reqHash, trans := p.prepare(req)
	msg, stopReason, usage, err := p.base.Complete(ctx, out)
	text := msg.Text()
	ev := EvidenceEvent{
		Kind:                "llm_call",
		Role:                p.meta.Role,
		TaskID:              p.meta.TaskID,
		ProfileID:           p.meta.ProfileID,
		Model:               p.meta.Model,
		Format:              p.meta.Format,
		OriginalRequestHash: originalHash,
		RequestHash:         reqHash,
		ResponseHash:        hashText(text),
		ResponseChars:       utf8.RuneCountInString(text),
		Transformations:     trans,
		DurationMS:          time.Since(start).Milliseconds(),
	}
	u := UsageSummary{InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens}
	if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens > 0 {
		ev.Usage = &u
	}
	if stopReason != "" {
		ev.Data = map[string]any{"stop_reason": stopReason}
	}
	verdict := AnalyzeResponse(text)
	switch {
	case ctx.Err() != nil:
		ev.Outcome = "cancelled"
		ev.Error = truncateErr(ctx.Err())
		v := Verdict{Outcome: "cancelled", Score: 0, Categories: []string{"cancelled"}}
		ev.Verdict = &v
	case err != nil:
		ev.Outcome = "error"
		ev.Error = truncateErr(err)
		v := Verdict{Outcome: "error", Score: 0, Categories: []string{"error"}}
		ev.Verdict = &v
	default:
		ev.Outcome = verdict.Outcome
		ev.Verdict = &verdict
	}
	if pp := p.rt.storeText(); pp {
		if ev.Data == nil {
			ev.Data = map[string]any{}
		}
		ev.Data["request_text"] = requestPlainText(&out)
		ev.Data["original_request_text"] = requestPlainText(&req)
		ev.Data["response_text"] = text
	}
	p.rt.record(ev)
	return msg, stopReason, usage, err
}

func truncateErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 1000 {
		return s[:1000] + "…"
	}
	return s
}

// requestPlainText renders a readable prompt preview for StoreText mode.
func requestPlainText(req *llm.CompletionRequest) string {
	var b strings.Builder
	for i, s := range req.System {
		fmt.Fprintf(&b, "--- system[%d] ---\n%s\n", i, s)
	}
	for i, m := range req.Messages {
		fmt.Fprintf(&b, "--- %s[%d] ---\n", m.Role, i)
		for _, blk := range m.Content {
			switch blk.Type {
			case llm.BlockText:
				b.WriteString(blk.Text)
				b.WriteString("\n")
			case llm.BlockThinking:
				b.WriteString("[thinking omitted]\n")
			case llm.BlockToolUse:
				fmt.Fprintf(&b, "[tool_use %s] %s %s\n", blk.Name, blk.ID, string(blk.Input))
			case llm.BlockToolResult:
				fmt.Fprintf(&b, "[tool_result %s] %s\n", blk.ToolUseID, blk.Text)
			}
		}
	}
	return b.String()
}

func (rt *Runtime) record(ev EvidenceEvent) {
	if rt == nil || rt.evidence == nil || !rt.EvidenceEnabled() {
		return
	}
	if _, err := rt.evidence.Append(ev); err != nil {
		log.Printf("[armor] evidence append failed: %v", err)
	}
}
