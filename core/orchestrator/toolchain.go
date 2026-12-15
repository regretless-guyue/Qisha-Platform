package orchestrator

import (
	"fmt"
	"strings"
	"sync"
)

// Toolchain describes a registered tool capability in the orchestration layer.
// Concrete MCP tool schemas live in modules/execution/mcp_bridge; this registry
// describes where a capability belongs in a mission and which agent can use it.
type Toolchain struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Stage        string   `json:"stage,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Executor     string   `json:"executor,omitempty"`
}

type ToolchainRegistry struct {
	mu    sync.RWMutex
	items map[string]Toolchain
	order []string
}

func NewToolchainRegistry() *ToolchainRegistry {
	return &ToolchainRegistry{items: make(map[string]Toolchain)}
}

func (r *ToolchainRegistry) Register(tool Toolchain) error {
	if r == nil {
		return fmt.Errorf("toolchain registry is nil")
	}
	tool.ID = strings.TrimSpace(tool.ID)
	if tool.ID == "" {
		return fmt.Errorf("toolchain id is required")
	}
	if strings.TrimSpace(tool.Name) == "" {
		tool.Name = tool.ID
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[tool.ID]; exists {
		return fmt.Errorf("toolchain %q already exists", tool.ID)
	}
	tool.Capabilities = append([]string(nil), tool.Capabilities...)
	r.items[tool.ID] = tool
	r.order = append(r.order, tool.ID)
	return nil
}

func (r *ToolchainRegistry) Get(id string) (Toolchain, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.items[id]
	return tool, ok
}

func (r *ToolchainRegistry) List() []Toolchain {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Toolchain, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.items[id])
	}
	return out
}

func (r *ToolchainRegistry) ByStage(stage string) []Toolchain {
	all := r.List()
	out := make([]Toolchain, 0)
	for _, tool := range all {
		if tool.Stage == stage {
			out = append(out, tool)
		}
	}
	return out
}

// ByCapability returns tools containing every requested capability (or all
// tools when capabilities is empty).
func (r *ToolchainRegistry) ByCapability(capabilities ...string) []Toolchain {
	all := r.List()
	out := make([]Toolchain, 0)
	for _, tool := range all {
		if hasAllCapabilities(tool.Capabilities, capabilities) {
			out = append(out, tool)
		}
	}
	return out
}

func hasAllCapabilities(available, wanted []string) bool {
	for _, need := range wanted {
		found := false
		for _, have := range available {
			if have == need {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
