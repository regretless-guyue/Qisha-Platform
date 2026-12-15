package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/c2"
	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/c2/c2mcp"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

// handleC2MCP intercepts tools/call requests for the audited C2 control tools.
// It returns handled=false for every other MCP request so the generic bridge
// keeps handling ordinary schema-described tools.
func (rt *qishaRuntime) handleC2MCP(ctx context.Context, raw []byte) ([]byte, bool) {
	if rt == nil || rt.dispatcher == nil {
		return nil, false
	}
	var req mcpbridge.RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.Method != "tools/call" {
		return nil, false
	}
	var params qishaCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return nil, false
	}
	name := strings.TrimSpace(params.Name)
	if !strings.HasPrefix(name, "c2.") {
		return nil, false
	}
	tool, ok := rt.tools.Get(name)
	if !ok {
		return nil, false
	}
	if strings.TrimSpace(params.TaskID) == "" {
		return mcpC2Error(req.ID, fmt.Errorf("task_id is required")), true
	}
	actor := strings.TrimSpace(params.Actor)
	if actor == "" {
		actor = "qisha-mcp"
	}
	target := strings.TrimSpace(params.Target)
	if target == "" {
		target = stringArg(params.Arguments, "target")
	}
	args := params.Arguments
	switch name {
	case "c2.listener.create":
		listener, err := rt.dispatcher.CreateListener(ctx, c2.ListenerRequest{
			Backend:    stringArg(args, "backend"),
			Name:       stringArg(args, "name"),
			Protocol:   stringArg(args, "protocol"),
			Bind:       stringArg(args, "bind"),
			Config:     optionMap(args["options"]),
			TaskID:     params.TaskID,
			Actor:      actor,
			Target:     target,
			Risk:       tool.Risk,
			ApprovalID: params.Approval,
			DryRun:     params.DryRun,
		})
		if err != nil {
			return mcpC2Error(req.ID, err), true
		}
		if params.DryRun {
			return mcpC2Result(req.ID, execution.Result{Output: `{"dry_run":true}`}), true
		}
		rawResult, _ := json.Marshal(listener)
		return mcpC2Result(req.ID, execution.Result{Output: string(rawResult)}), true
	case "c2.task":
		result, err := rt.dispatcher.Submit(ctx, c2.SubmitRequest{
			Backend:    stringArg(args, "backend"),
			SessionID:  stringArg(args, "session_id"),
			Action:     stringArg(args, "action"),
			Args:       stringSlice(args["args"]),
			TaskID:     params.TaskID,
			Actor:      actor,
			Target:     target,
			Risk:       tool.Risk,
			ApprovalID: params.Approval,
			DryRun:     params.DryRun,
		})
		if err != nil {
			return mcpC2Error(req.ID, err), true
		}
		return mcpC2Result(req.ID, execution.Result{
			Output:    result.Output,
			ExitCode:  result.ExitCode,
			TimedOut:  result.TimedOut,
			Truncated: result.Truncated,
		}), true
	case "c2.payload.build":
		payload, err := rt.dispatcher.BuildPayload(ctx, c2.PayloadRequest{
			Backend: stringArg(args, "backend"),
			Spec: c2.PayloadSpec{
				Name:    stringArg(args, "payload_name"),
				OS:      stringArg(args, "os"),
				Arch:    stringArg(args, "arch"),
				Format:  stringArg(args, "format"),
				Options: optionMap(args["options"]),
			},
			TaskID:     params.TaskID,
			Actor:      actor,
			Target:     target,
			Risk:       tool.Risk,
			ApprovalID: params.Approval,
			DryRun:     params.DryRun,
		})
		if err != nil {
			return mcpC2Error(req.ID, err), true
		}
		if params.DryRun {
			return mcpC2Result(req.ID, execution.Result{Output: `{"dry_run":true}`}), true
		}
		rawResult, _ := json.Marshal(payload)
		return mcpC2Result(req.ID, execution.Result{Output: string(rawResult)}), true
	default:
		return mcpC2Error(req.ID, fmt.Errorf("unsupported c2 tool %q", name)), true
	}
}

func mcpC2Result(id any, result execution.Result) []byte {
	text, _ := json.Marshal(result)
	reply, _ := json.Marshal(mcpbridge.RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"isError":           false,
			"structuredContent": result,
		},
	})
	return reply
}

func mcpC2Error(id any, err error) []byte {
	text := err.Error()
	reply, _ := json.Marshal(mcpbridge.RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"content":           []map[string]any{{"type": "text", "text": text}},
			"isError":           true,
			"structuredContent": map[string]any{"error": text},
		},
	})
	return reply
}

func stringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if value, ok := args[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func stringSlice(value any) []string {
	switch v := value.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func optionMap(value any) map[string]string {
	return c2mcp.ParseOptions(stringSlice(value))
}
