package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
)

// Bridge turns schema-described tool calls into execution.Request values and
// sends them through the shared execution gateway.
type Bridge struct {
	registry *Registry
	gateway  *execution.Gateway
}

func NewBridge(registry *Registry, gateway *execution.Gateway) (*Bridge, error) {
	if registry == nil {
		return nil, errors.New("mcp bridge: registry is required")
	}
	if gateway == nil {
		return nil, errors.New("mcp bridge: execution gateway is required")
	}
	return &Bridge{registry: registry, gateway: gateway}, nil
}

// CallRequest is the host-facing (and MCP tools/call) request shape.
type CallRequest struct {
	TaskID     string         `json:"task_id"`
	Actor      string         `json:"actor,omitempty"`
	Tool       string         `json:"name"`
	Target     string         `json:"target,omitempty"`
	Arguments  map[string]any `json:"arguments"`
	ApprovalID string         `json:"approval_id,omitempty"`
	DryRun     bool           `json:"dry_run,omitempty"`
}

// Call validates the schema, expands the configured argv template, and invokes
// the execution gateway. No command is run directly by this package.
func (b *Bridge) Call(ctx context.Context, req CallRequest) (execution.Result, error) {
	if b == nil {
		return execution.Result{}, errors.New("mcp bridge is nil")
	}
	tool, ok := b.registry.Get(req.Tool)
	if !ok {
		return execution.Result{}, fmt.Errorf("unknown tool %q", req.Tool)
	}
	args := make(map[string]any, len(req.Arguments)+1)
	for k, v := range req.Arguments {
		args[k] = v
	}
	target := strings.TrimSpace(req.Target)
	if target != "" {
		if _, exists := args[tool.TargetParam]; !exists {
			args[tool.TargetParam] = target
		}
	}
	if target == "" {
		if value, exists := args[tool.TargetParam]; exists {
			if text, ok := value.(string); ok {
				target = strings.TrimSpace(text)
			}
		}
	}
	if target == "" {
		return execution.Result{}, fmt.Errorf("tool %s: target argument %q is required", tool.Name, tool.TargetParam)
	}
	argv, err := BuildArgs(tool, args)
	if err != nil {
		return execution.Result{}, fmt.Errorf("tool %s: %w", tool.Name, err)
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "mcp-bridge"
	}
	execReq := execution.Request{
		TaskID:     req.TaskID,
		Actor:      actor,
		Tool:       tool.Command.Executable,
		Target:     target,
		Args:       argv,
		Risk:       tool.Risk,
		Timeout:    tool.Command.Timeout(),
		ApprovalID: req.ApprovalID,
		DryRun:     req.DryRun,
		Metadata: map[string]string{
			"mcp_tool": tool.Name,
			"category": tool.Category,
		},
	}
	return b.gateway.Execute(ctx, execReq)
}

// Tools returns MCP tools/list data.
func (b *Bridge) Tools() []MCPTool {
	if b == nil || b.registry == nil {
		return nil
	}
	return b.registry.MCPTools()
}

// RPCRequest is a JSON-RPC 2.0 request object.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is the JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// RPCResponse is the JSON-RPC 2.0 response object.
type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

type callParams struct {
	Name       string         `json:"name"`
	Arguments  map[string]any `json:"arguments"`
	TaskID     string         `json:"task_id"`
	Target     string         `json:"target,omitempty"`
	Actor      string         `json:"actor,omitempty"`
	ApprovalID string         `json:"approval_id,omitempty"`
	DryRun     bool           `json:"dry_run,omitempty"`
}

// HandleRPC handles the small MCP JSON-RPC surface: initialize, ping,
// tools/list, and tools/call. Call errors are returned as MCP tool results with
// isError=true; protocol errors use standard JSON-RPC error codes.
func (b *Bridge) HandleRPC(ctx context.Context, raw []byte) []byte {
	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalRPC(RPCResponse{JSONRPC: "2.0", Error: &RPCError{Code: -32700, Message: "parse error"}})
	}
	reply := func(result any, rpcErr *RPCError) []byte {
		return marshalRPC(RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rpcErr})
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		return reply(nil, &RPCError{Code: -32600, Message: "invalid request"})
	}
	switch req.Method {
	case "initialize":
		return reply(map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": b.registry.ServerName(), "version": "0.1.0"},
		}, nil)
	case "ping":
		return reply(map[string]any{}, nil)
	case "tools/list":
		return reply(map[string]any{"tools": b.Tools()}, nil)
	case "tools/call":
		var params callParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return reply(nil, &RPCError{Code: -32602, Message: "invalid params"})
		}
		if strings.TrimSpace(params.TaskID) == "" {
			return reply(nil, &RPCError{Code: -32602, Message: "task_id is required"})
		}
		result, err := b.Call(ctx, CallRequest{
			TaskID:     params.TaskID,
			Actor:      params.Actor,
			Tool:       params.Name,
			Target:     params.Target,
			Arguments:  params.Arguments,
			ApprovalID: params.ApprovalID,
			DryRun:     params.DryRun,
		})
		if err != nil {
			text := err.Error()
			return reply(map[string]any{
				"content":           []map[string]any{{"type": "text", "text": text}},
				"isError":           true,
				"structuredContent": map[string]any{"error": text},
			}, nil)
		}
		text, _ := json.Marshal(result)
		return reply(map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"isError":           false,
			"structuredContent": result,
		}, nil)
	default:
		return reply(nil, &RPCError{Code: -32601, Message: "method not found"})
	}
}

func marshalRPC(resp RPCResponse) []byte {
	out, err := json.Marshal(resp)
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	return out
}
