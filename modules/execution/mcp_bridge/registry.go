package mcpbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/core/execution"
)

var (
	toolNamePattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	placeholderRe    = regexp.MustCompile(`\{\{([A-Za-z_][A-Za-z0-9_]*)\}\}`)
	placeholderExact = regexp.MustCompile(`^\{\{([A-Za-z_][A-Za-z0-9_]*)\}\}$`)
)

// CommandTemplate is a configurable argv template. It contains no shell
// metacharacter interpretation; every element is passed directly to exec.
type CommandTemplate struct {
	Executable     string   `json:"executable"`
	Args           []string `json:"args"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

// Tool is one schema-described executable capability.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Category    string          `json:"category"`
	Risk        execution.Risk  `json:"risk"`
	TargetParam string          `json:"target_param"`
	Command     CommandTemplate `json:"command"`
	InputSchema Schema          `json:"input_schema"`
	// Optional catalogue metadata used by the operator UI. These fields do not
	// affect execution or validation and are omitted when empty.
	Module     string   `json:"module,omitempty"`
	Homepage   string   `json:"homepage,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Featured   bool     `json:"featured,omitempty"`
	ModuleNote string   `json:"module_note,omitempty"`
}

// Config is the JSON/YAML-friendly tool registry file shape.
type Config struct {
	ServerName string `json:"server_name,omitempty"`
	Tools      []Tool `json:"tools"`
}

// Registry stores validated tools. Registration is immutable after startup in
// normal use, but is concurrency-safe.
type Registry struct {
	mu         sync.RWMutex
	serverName string
	tools      map[string]Tool
	order      []string
}

func NewRegistry(serverName string) *Registry {
	if strings.TrimSpace(serverName) == "" {
		serverName = "qisha-mcp-bridge"
	}
	return &Registry{serverName: serverName, tools: make(map[string]Tool)}
}

func (r *Registry) ServerName() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.serverName
}

// Register validates and adds one tool. Validation includes schema shape,
// placeholder names, risk grade, target parameter and executable presence.
func (r *Registry) Register(tool Tool) error {
	if r == nil {
		return errors.New("registry is nil")
	}
	if !toolNamePattern.MatchString(tool.Name) {
		return fmt.Errorf("invalid tool name %q", tool.Name)
	}
	if strings.TrimSpace(tool.Description) == "" {
		return fmt.Errorf("tool %s: description is required", tool.Name)
	}
	if strings.TrimSpace(tool.Category) == "" {
		return fmt.Errorf("tool %s: category is required", tool.Name)
	}
	if !tool.Risk.Valid() {
		return fmt.Errorf("tool %s: invalid risk %q", tool.Name, tool.Risk)
	}
	if strings.TrimSpace(tool.TargetParam) == "" {
		return fmt.Errorf("tool %s: target_param is required", tool.Name)
	}
	if _, ok := tool.InputSchema.Properties[tool.TargetParam]; !ok {
		return fmt.Errorf("tool %s: target_param %q is not in input schema", tool.Name, tool.TargetParam)
	}
	if err := tool.InputSchema.Validate(); err != nil {
		return fmt.Errorf("tool %s: %w", tool.Name, err)
	}
	if strings.TrimSpace(tool.Command.Executable) == "" {
		return fmt.Errorf("tool %s: command.executable is required", tool.Name)
	}
	if strings.ContainsAny(tool.Command.Executable, "\x00\r\n") {
		return fmt.Errorf("tool %s: executable contains control characters", tool.Name)
	}
	if tool.Command.TimeoutSeconds < 0 {
		return fmt.Errorf("tool %s: timeout_seconds must not be negative", tool.Name)
	}
	for _, arg := range tool.Command.Args {
		names, err := placeholderNames(arg)
		if err != nil {
			return fmt.Errorf("tool %s: %w", tool.Name, err)
		}
		for _, name := range names {
			if _, ok := tool.InputSchema.Properties[name]; !ok {
				return fmt.Errorf("tool %s: argument template references unknown property %q", tool.Name, name)
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[tool.Name]; exists {
		return fmt.Errorf("tool %s is already registered", tool.Name)
	}
	r.tools[tool.Name] = tool
	r.order = append(r.order, tool.Name)
	return nil
}

func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

func (r *Registry) Tools() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Tool, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.tools[name])
	}
	return out
}

// MCPTool is the wire representation returned by MCP tools/list.
type MCPTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema Schema         `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func (r *Registry) MCPTools() []MCPTool {
	tools := r.Tools()
	out := make([]MCPTool, 0, len(tools))
	for _, tool := range tools {
		out = append(out, MCPTool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
			Annotations: map[string]any{
				"risk":         tool.Risk,
				"category":     tool.Category,
				"target_param": tool.TargetParam,
				"readOnlyHint": RiskRank(tool.Risk) <= 1,
			},
		})
	}
	return out
}

// LoadConfig parses and validates a registry config.
func LoadConfig(data []byte) (*Registry, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("decode mcp bridge config: %w", err)
	}
	reg := NewRegistry(cfg.ServerName)
	for _, tool := range cfg.Tools {
		if err := reg.Register(tool); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// LoadConfigFile loads a registry from a JSON file.
func LoadConfigFile(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read mcp bridge config %s: %w", filepath.Clean(path), err)
	}
	reg, err := LoadConfig(data)
	if err != nil {
		return nil, fmt.Errorf("load mcp bridge config %s: %w", filepath.Clean(path), err)
	}
	return reg, nil
}

func placeholderNames(template string) ([]string, error) {
	if strings.Contains(template, "{{") != strings.Contains(template, "}}") {
		return nil, fmt.Errorf("argument template has an unmatched placeholder: %q", template)
	}
	matches := placeholderRe.FindAllStringSubmatch(template, -1)
	names := make([]string, 0, len(matches))
	replaced := placeholderRe.ReplaceAllString(template, "")
	if strings.Contains(replaced, "{{") || strings.Contains(replaced, "}}") {
		return nil, fmt.Errorf("argument template has a malformed placeholder: %q", template)
	}
	for _, m := range matches {
		names = append(names, m[1])
	}
	return names, nil
}

// BuildArgs validates arguments and expands the argv template. A whole-value
// placeholder for an array produces one argv element per item; arrays are not
// allowed inside a mixed literal because that would silently concatenate.
func BuildArgs(tool Tool, arguments map[string]any) ([]string, error) {
	args := applyDefaults(tool.InputSchema, arguments)
	if err := tool.InputSchema.ValidateArgs(args); err != nil {
		return nil, err
	}
	argv := make([]string, 0, len(tool.Command.Args))
	for _, template := range tool.Command.Args {
		matches := placeholderRe.FindAllStringSubmatchIndex(template, -1)
		if len(matches) == 0 {
			if strings.Contains(template, "{{") || strings.Contains(template, "}}") {
				return nil, fmt.Errorf("malformed argument template %q", template)
			}
			argv = append(argv, template)
			continue
		}
		if len(matches) == 1 && matches[0][0] == 0 && matches[0][1] == len(template) {
			name := template[matches[0][2]:matches[0][3]]
			value, ok := args[name]
			if !ok || value == nil {
				continue
			}
			if list, isList := asSlice(value); isList {
				for i, item := range list {
					if item == nil {
						continue
					}
					text, err := formatScalar(item)
					if err != nil {
						return nil, fmt.Errorf("argument %q[%d]: %w", name, i, err)
					}
					argv = append(argv, text)
				}
				continue
			}
			text, err := formatScalar(value)
			if err != nil {
				return nil, fmt.Errorf("argument %q: %w", name, err)
			}
			argv = append(argv, text)
			continue
		}
		var b strings.Builder
		last := 0
		for _, m := range matches {
			b.WriteString(template[last:m[0]])
			name := template[m[2]:m[3]]
			value, ok := args[name]
			if !ok || value == nil {
				last = m[1]
				continue
			}
			if _, isList := asSlice(value); isList {
				return nil, fmt.Errorf("argument %q: array values must occupy a whole template argument", name)
			}
			if _, isMap := value.(map[string]any); isMap {
				return nil, fmt.Errorf("argument %q: object values cannot be substituted into an argument", name)
			}
			text, err := formatScalar(value)
			if err != nil {
				return nil, fmt.Errorf("argument %q: %w", name, err)
			}
			b.WriteString(text)
			last = m[1]
		}
		b.WriteString(template[last:])
		argv = append(argv, b.String())
	}
	return argv, nil
}

func asSlice(value any) ([]any, bool) {
	switch v := value.(type) {
	case []any:
		return v, true
	case []string:
		out := make([]any, len(v))
		for i := range v {
			out[i] = v[i]
		}
		return out, true
	default:
		return nil, false
	}
}

func formatScalar(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case bool:
		return strconv.FormatBool(v), nil
	case int:
		return strconv.Itoa(v), nil
	case int8:
		return strconv.FormatInt(int64(v), 10), nil
	case int16:
		return strconv.FormatInt(int64(v), 10), nil
	case int32:
		return strconv.FormatInt(int64(v), 10), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case uint:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint64:
		return strconv.FormatUint(v, 10), nil
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case json.Number:
		return v.String(), nil
	default:
		return "", fmt.Errorf("unsupported scalar type %T", value)
	}
}

func (c CommandTemplate) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return 2 * time.Minute
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// DefaultConfig contains configurable sample definitions used when the host
// has no tool registry file. The executable names and argument templates are
// part of this config and can be replaced without changing code.
func DefaultConfig() Config {
	return Config{
		ServerName: "qisha-mcp-bridge",
		Tools: []Tool{
			{
				Name:        "nmap_scan",
				Description: "Run a version and port scan against a target.",
				Category:    "recon",
				Risk:        execution.RiskLow,
				TargetParam: "target",
				Command:     CommandTemplate{Executable: "nmap", Args: []string{"-sV", "-p", "{{ports}}", "{{target}}"}, TimeoutSeconds: 600},
				InputSchema: Schema{
					Type: "object",
					Properties: map[string]Property{
						"target": {Type: "string", Description: "Hostname or IP address."},
						"ports":  {Type: "string", Description: "Port range passed to -p.", Default: "1-1000"},
					},
					Required: []string{"target"},
				},
			},
			{
				Name:        "httpx_probe",
				Description: "Probe a target URL and report status code and title.",
				Category:    "recon",
				Risk:        execution.RiskLow,
				TargetParam: "target",
				Command:     CommandTemplate{Executable: "httpx", Args: []string{"-u", "{{target}}", "-silent", "-status-code", "-title"}, TimeoutSeconds: 120},
				InputSchema: Schema{
					Type: "object",
					Properties: map[string]Property{
						"target": {Type: "string", Description: "URL to probe."},
					},
					Required: []string{"target"},
				},
			},
			{
				Name:        "nuclei_scan",
				Description: "Run nuclei templates against a target.",
				Category:    "recon",
				Risk:        execution.RiskMedium,
				TargetParam: "target",
				Command:     CommandTemplate{Executable: "nuclei", Args: []string{"-u", "{{target}}", "-severity", "{{severity}}", "-silent"}, TimeoutSeconds: 900},
				InputSchema: Schema{
					Type: "object",
					Properties: map[string]Property{
						"target":   {Type: "string", Description: "URL to scan."},
						"severity": {Type: "string", Description: "Comma-separated severities.", Default: "low,medium,high,critical"},
					},
					Required: []string{"target"},
				},
			},
			{
				Name:        "ffuf_dir",
				Description: "Run a directory fuzz against a target.",
				Category:    "recon",
				Risk:        execution.RiskMedium,
				TargetParam: "target",
				Command:     CommandTemplate{Executable: "ffuf", Args: []string{"-u", "https://{{target}}/FUZZ", "-w", "{{wordlist}}", "-t", "{{threads}}", "-rate", "{{rate}}", "-mc", "200,204,301,302,403"}, TimeoutSeconds: 900},
				InputSchema: Schema{
					Type: "object",
					Properties: map[string]Property{
						"target":   {Type: "string", Description: "Hostname to fuzz."},
						"wordlist": {Type: "string", Description: "Configured wordlist path."},
						"threads":  {Type: "integer", Description: "Worker count.", Default: 20},
						"rate":     {Type: "integer", Description: "Requests per second.", Default: 20},
					},
					Required: []string{"target", "wordlist"},
				},
			},
			{
				Name:        "sqlmap_scan",
				Description: "Run a bounded sqlmap check against an authorised URL.",
				Category:    "web",
				Risk:        execution.RiskHigh,
				TargetParam: "target",
				Command:     CommandTemplate{Executable: "sqlmap", Args: []string{"-u", "{{url}}", "--batch", "--level", "{{level}}", "--risk", "{{risk}}", "--random-agent"}, TimeoutSeconds: 900},
				InputSchema: Schema{
					Type: "object",
					Properties: map[string]Property{
						"target": {Type: "string", Description: "Execution target label for evidence."},
						"url":    {Type: "string", Description: "URL with query parameters."},
						"level":  {Type: "integer", Description: "sqlmap level 1-5.", Default: 1, Enum: []any{1, 2, 3, 4, 5}},
						"risk":   {Type: "integer", Description: "sqlmap risk 1-3.", Default: 1, Enum: []any{1, 2, 3}},
					},
					Required: []string{"target", "url"},
				},
			},
		},
	}
}

// DefaultRegistry builds the default registry. Startup must treat an error as
// a programming/configuration fault, not silently ignore it.
func DefaultRegistry() (*Registry, error) {
	cfg := DefaultConfig()
	reg := NewRegistry(cfg.ServerName)
	for _, tool := range cfg.Tools {
		if err := reg.Register(tool); err != nil {
			return nil, err
		}
	}
	return reg, nil
}
