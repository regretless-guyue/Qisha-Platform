// Package c2mcp exposes the audited C2 control surface as schema-described MCP
// tools. Listener, task and payload requests are intercepted by the server's
// Qisha MCP endpoint and routed through core/c2.Dispatcher, which in turn sends
// every control action through the shared execution gateway and evidence log.
package c2mcp

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

// Tools returns the C2 MCP tool descriptors. The executable strings are audit
// tool names consumed by core/c2.GatewayExecutor; they are never shell commands.
func Tools() []mcpbridge.Tool {
	arrayProp := &mcpbridge.Property{Type: "string"}
	return []mcpbridge.Tool{
		{
			Name:        "c2.listener.create",
			Description: "Create a C2 listener through the execution gateway. Backend configuration and credentials stay in the backend adapter.",
			Category:    "c2",
			Risk:        execution.RiskHigh,
			TargetParam: "target",
			Command: mcpbridge.CommandTemplate{
				Executable:     "c2.listener",
				Args:           []string{"--backend", "{{backend}}", "--name", "{{name}}", "--protocol", "{{protocol}}", "--bind", "{{bind}}", "--options", "{{options}}"},
				TimeoutSeconds: 60,
			},
			InputSchema: mcpbridge.Schema{
				Type: "object",
				Properties: map[string]mcpbridge.Property{
					"backend":  {Type: "string", Description: "Registered C2 backend name (for example sliver, havoc or mesh)."},
					"name":     {Type: "string", Description: "Operator-defined listener name."},
					"protocol": {Type: "string", Description: "Listener transport, such as http, https, mtls or tcp."},
					"bind":     {Type: "string", Description: "Bind address exposed by the backend adapter."},
					"options":  {Type: "array", Items: arrayProp, Description: "Optional key=value backend options."},
					"target":   {Type: "string", Description: "Logical task asset target (required by the execution gateway)."},
				},
				Required: []string{"backend", "name", "protocol", "target"},
			},
		},
		{
			Name:        "c2.task",
			Description: "Submit an operator task to an existing C2 session (authorized operator session only).",
			Category:    "c2",
			Risk:        execution.RiskHigh,
			TargetParam: "target",
			Command: mcpbridge.CommandTemplate{
				Executable:     "c2.task",
				Args:           []string{"--backend", "{{backend}}", "--session", "{{session_id}}", "--action", "{{action}}", "--", "{{args}}"},
				TimeoutSeconds: 600,
			},
			InputSchema: mcpbridge.Schema{
				Type: "object",
				Properties: map[string]mcpbridge.Property{
					"backend":    {Type: "string", Description: "Registered C2 backend name."},
					"session_id": {Type: "string", Description: "Existing C2 session identifier."},
					"action":     {Type: "string", Description: "Backend action, such as exec, upload, download or shell."},
					"args":       {Type: "array", Items: arrayProp, Description: "Action arguments."},
					"target":     {Type: "string", Description: "Logical task asset target (required by the execution gateway)."},
				},
				Required: []string{"backend", "session_id", "action", "target"},
			},
		},
		{
			Name:        "c2.payload.build",
			Description: "Ask a C2 backend to build a payload artifact and return its backend-owned reference.",
			Category:    "c2",
			Risk:        execution.RiskHigh,
			TargetParam: "target",
			Command: mcpbridge.CommandTemplate{
				Executable:     "c2.payload",
				Args:           []string{"--backend", "{{backend}}", "--payload", "{{payload_name}}", "--os", "{{os}}", "--arch", "{{arch}}", "--format", "{{format}}", "--options", "{{options}}"},
				TimeoutSeconds: 300,
			},
			InputSchema: mcpbridge.Schema{
				Type: "object",
				Properties: map[string]mcpbridge.Property{
					"backend":      {Type: "string", Description: "Registered C2 backend name."},
					"payload_name": {Type: "string", Description: "Backend-defined payload profile name."},
					"os":           {Type: "string", Description: "Target operating system."},
					"arch":         {Type: "string", Description: "Target architecture."},
					"format":       {Type: "string", Description: "Output format, such as exe, shared object or shellcode."},
					"options":      {Type: "array", Items: arrayProp, Description: "Optional key=value backend options."},
					"target":       {Type: "string", Description: "Logical task asset target (required by the execution gateway)."},
				},
				Required: []string{"backend", "payload_name", "target"},
			},
		},
	}
}

// Register adds the C2 tool descriptors to a registry. Existing tools are left
// untouched; duplicate names are reported so misconfiguration stays visible.
func Register(reg *mcpbridge.Registry) error {
	if reg == nil {
		return fmt.Errorf("c2 mcp: registry is nil")
	}
	for _, tool := range Tools() {
		if _, exists := reg.Get(tool.Name); exists {
			return fmt.Errorf("c2 mcp: tool %q is already registered", tool.Name)
		}
	}
	for _, tool := range Tools() {
		if err := reg.Register(tool); err != nil {
			return err
		}
	}
	return nil
}

// ParseOptions converts repeated key=value strings into a string map.
func ParseOptions(options []string) map[string]string {
	out := map[string]string{}
	for _, item := range options {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		key, value, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}
