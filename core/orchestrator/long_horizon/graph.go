package longhorizon

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ErrInvalidGraph marks graph validation failures (unknown dependencies,
// cycles, duplicate IDs, invalid statuses).
var ErrInvalidGraph = errors.New("longhorizon: invalid graph")

// GraphSnapshot is the JSON-serializable state of a Graph.
type GraphSnapshot struct {
	Tasks []TaskNode `json:"tasks"`
}

// Graph is a concurrency-safe in-memory Task Dependency Graph. Definitions are
// supplied by planners (or by callers/tests via ApplyDefinitions); runtime
// state (status, attempts, last_error) is owned by the Controller.
type Graph struct {
	mu    sync.RWMutex
	nodes map[string]*TaskNode
	order []string
}

// NewGraph returns an empty graph.
func NewGraph() *Graph {
	return &Graph{nodes: make(map[string]*TaskNode)}
}

// ApplyDefinitions atomically inserts new task definitions or updates existing
// definitions. For existing tasks only definition fields change; runtime fields
// (status, attempts, last_error) are preserved.
//
// Update semantics: non-empty Title/Description/Role replace the old value,
// non-nil Dependencies/Commands replace the old list, positive MaxAttempts
// replaces the old limit, and Metadata is merged key-wise (nil deletes a key).
// New tasks always start pending/ready and then Refresh is applied.
func (g *Graph) ApplyDefinitions(tasks []TaskNode) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	oldNodes := cloneNodeMap(g.nodes)
	oldOrder := cloneStrings(g.order)

	for _, in := range tasks {
		task := in.Clone()
		task.ID = strings.TrimSpace(task.ID)
		if task.ID == "" {
			g.nodes, g.order = oldNodes, oldOrder
			return fmt.Errorf("%w: task id is required", ErrInvalidGraph)
		}
		if task.MaxAttempts < 0 {
			g.nodes, g.order = oldNodes, oldOrder
			return fmt.Errorf("%w: task %q has negative max_attempts", ErrInvalidGraph, task.ID)
		}

		if existing, ok := g.nodes[task.ID]; ok {
			if strings.TrimSpace(task.Title) != "" {
				existing.Title = task.Title
			}
			if strings.TrimSpace(task.Description) != "" {
				existing.Description = task.Description
			}
			if strings.TrimSpace(task.Role) != "" {
				existing.Role = task.Role
			}
			if task.Dependencies != nil {
				existing.Dependencies = cloneStrings(task.Dependencies)
			}
			if task.Commands != nil {
				existing.Commands = cloneCommands(task.Commands)
			}
			if task.MaxAttempts > 0 {
				existing.MaxAttempts = task.MaxAttempts
			}
			if task.Metadata != nil {
				existing.Metadata = mergeMetadata(existing.Metadata, task.Metadata)
			}
			continue
		}

		task.Status = StatusPending
		task.Attempts = 0
		task.LastError = ""
		g.nodes[task.ID] = &task
		g.order = append(g.order, task.ID)
	}

	if err := validateGraphLocked(g.nodes); err != nil {
		g.nodes, g.order = oldNodes, oldOrder
		return err
	}
	g.refreshLocked()
	return nil
}

// Task returns a copy of a task.
func (g *Graph) Task(id string) (TaskNode, bool) {
	if g == nil {
		return TaskNode{}, false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	node, ok := g.nodes[id]
	if !ok {
		return TaskNode{}, false
	}
	return node.Clone(), true
}

// Tasks returns copies of all tasks in insertion order.
func (g *Graph) Tasks() []TaskNode {
	if g == nil {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]TaskNode, 0, len(g.order))
	for _, id := range g.order {
		out = append(out, g.nodes[id].Clone())
	}
	return out
}

// Snapshot returns a JSON-serializable copy of the graph state.
func (g *Graph) Snapshot() GraphSnapshot {
	return GraphSnapshot{Tasks: g.Tasks()}
}

// Restore validates and replaces the whole graph from a snapshot. A running
// task cannot be meaningfully resumed in-process, so it is restored as pending
// with its attempt count preserved. Ready/blocked statuses are recomputed.
func (g *Graph) Restore(snap GraphSnapshot) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	nodes := make(map[string]*TaskNode, len(snap.Tasks))
	order := make([]string, 0, len(snap.Tasks))
	for _, in := range snap.Tasks {
		task := in.Clone()
		task.ID = strings.TrimSpace(task.ID)
		if task.ID == "" {
			return fmt.Errorf("%w: task id is required", ErrInvalidGraph)
		}
		if _, exists := nodes[task.ID]; exists {
			return fmt.Errorf("%w: duplicate task id %q", ErrInvalidGraph, task.ID)
		}
		if task.Attempts < 0 {
			return fmt.Errorf("%w: task %q has negative attempts", ErrInvalidGraph, task.ID)
		}
		status := task.Status.Normalize()
		if status == "" || status == StatusRunning {
			status = StatusPending
		}
		if !status.Valid() {
			return fmt.Errorf("%w: task %q has invalid status %q", ErrInvalidGraph, task.ID, task.Status)
		}
		if status == StatusReady || status == StatusBlocked {
			status = StatusPending
		}
		task.Status = status
		nodes[task.ID] = &task
		order = append(order, task.ID)
	}
	if err := validateGraphLocked(nodes); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.nodes = nodes
	g.order = order
	g.refreshLocked()
	return nil
}

// Validate checks dependencies and cycles.
func (g *Graph) Validate() error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return validateGraphLocked(g.nodes)
}

// Refresh recomputes pending/blocked/ready statuses from dependencies. Running,
// completed and failed tasks are left untouched.
func (g *Graph) Refresh() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refreshLocked()
}

// Ready returns ready tasks in insertion order after refreshing statuses.
func (g *Graph) Ready() []TaskNode {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refreshLocked()
	return g.tasksWithStatusLocked(StatusReady)
}

// Blocked returns blocked tasks in insertion order after refreshing statuses.
func (g *Graph) Blocked() []TaskNode {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refreshLocked()
	return g.tasksWithStatusLocked(StatusBlocked)
}

// AllCompleted reports whether every task (if any) is completed.
func (g *Graph) AllCompleted() bool {
	if g == nil {
		return true
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, id := range g.order {
		if g.nodes[id].Status != StatusCompleted {
			return false
		}
	}
	return true
}

// SetStatus updates a task's runtime status and refreshes derived statuses.
func (g *Graph) SetStatus(id string, status TaskStatus) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	status = status.Normalize()
	if !status.Valid() {
		return fmt.Errorf("%w: invalid task status %q", ErrInvalidGraph, status)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	node, ok := g.nodes[id]
	if !ok {
		return fmt.Errorf("%w: unknown task %q", ErrInvalidGraph, id)
	}
	node.Status = status
	g.refreshLocked()
	return nil
}

// SetAttempts updates a task's attempt count.
func (g *Graph) SetAttempts(id string, attempts int) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	if attempts < 0 {
		return fmt.Errorf("%w: negative attempts for task %q", ErrInvalidGraph, id)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	node, ok := g.nodes[id]
	if !ok {
		return fmt.Errorf("%w: unknown task %q", ErrInvalidGraph, id)
	}
	node.Attempts = attempts
	return nil
}

// SetLastError records the latest failure reason for a task.
func (g *Graph) SetLastError(id, message string) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	node, ok := g.nodes[id]
	if !ok {
		return fmt.Errorf("%w: unknown task %q", ErrInvalidGraph, id)
	}
	node.LastError = message
	return nil
}

// PrepareRetry clears failure state and marks a task pending; Refresh then
// derives ready/blocked. Attempts are preserved unless resetAttempts is true.
func (g *Graph) PrepareRetry(id string, resetAttempts bool) error {
	if g == nil {
		return errors.New("longhorizon: nil graph")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	node, ok := g.nodes[id]
	if !ok {
		return fmt.Errorf("%w: unknown task %q", ErrInvalidGraph, id)
	}
	node.Status = StatusPending
	node.LastError = ""
	if resetAttempts {
		node.Attempts = 0
	}
	g.refreshLocked()
	return nil
}

// ResetTask fully resets a task (pending, attempts=0, no error).
func (g *Graph) ResetTask(id string) error {
	return g.PrepareRetry(id, true)
}

// Descendants returns the transitive dependents of id in deterministic order.
func (g *Graph) Descendants(id string) ([]string, error) {
	if g == nil {
		return nil, errors.New("longhorizon: nil graph")
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if _, ok := g.nodes[id]; !ok {
		return nil, fmt.Errorf("%w: unknown task %q", ErrInvalidGraph, id)
	}
	return g.descendantsLocked(id), nil
}

// Backtrack resets target and all of its transitive dependents to pending.
// The target keeps its attempt count when it still has an unused alternative
// (so the next execution picks the next command), otherwise its attempts reset
// to zero. Descendants always get attempts reset and errors cleared.
func (g *Graph) Backtrack(target string) ([]string, error) {
	if g == nil {
		return nil, errors.New("longhorizon: nil graph")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	node, ok := g.nodes[target]
	if !ok {
		return nil, fmt.Errorf("%w: unknown backtrack target %q", ErrInvalidGraph, target)
	}
	ids := append([]string{target}, g.descendantsLocked(target)...)
	for _, id := range ids {
		n := g.nodes[id]
		n.Status = StatusPending
		n.LastError = ""
		if id == target {
			if n.Attempts >= n.AttemptLimit() {
				n.Attempts = 0
			}
		} else {
			n.Attempts = 0
		}
	}
	_ = node
	g.refreshLocked()
	return ids, nil
}

func (g *Graph) tasksWithStatusLocked(status TaskStatus) []TaskNode {
	out := make([]TaskNode, 0)
	for _, id := range g.order {
		if n := g.nodes[id]; n.Status == status {
			out = append(out, n.Clone())
		}
	}
	return out
}

func (g *Graph) refreshLocked() {
	for _, id := range g.order {
		n := g.nodes[id]
		switch n.Status {
		case StatusPending, StatusBlocked, StatusReady, "":
			ready := true
			for _, dep := range n.Dependencies {
				d, ok := g.nodes[dep]
				if !ok || d.Status != StatusCompleted {
					ready = false
					break
				}
			}
			if ready {
				n.Status = StatusReady
			} else {
				n.Status = StatusBlocked
			}
		}
	}
}

func (g *Graph) descendantsLocked(root string) []string {
	seen := map[string]bool{root: true}
	queue := []string{root}
	out := make([]string, 0)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, id := range g.order {
			if seen[id] {
				continue
			}
			n := g.nodes[id]
			for _, dep := range n.Dependencies {
				if dep == current {
					seen[id] = true
					out = append(out, id)
					queue = append(queue, id)
					break
				}
			}
		}
	}
	return out
}

func validateGraphLocked(nodes map[string]*TaskNode) error {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	for id, node := range nodes {
		if node == nil {
			return fmt.Errorf("%w: task %q is nil", ErrInvalidGraph, id)
		}
		if node.ID != id {
			return fmt.Errorf("%w: task key %q does not match id %q", ErrInvalidGraph, id, node.ID)
		}
		for _, dep := range node.Dependencies {
			if strings.TrimSpace(dep) == "" {
				return fmt.Errorf("%w: task %q has an empty dependency", ErrInvalidGraph, id)
			}
			if dep == id {
				return fmt.Errorf("%w: task %q depends on itself", ErrInvalidGraph, id)
			}
			if _, ok := nodes[dep]; !ok {
				return fmt.Errorf("%w: task %q depends on unknown task %q", ErrInvalidGraph, id, dep)
			}
		}
	}
	state := make(map[string]int, len(nodes))
	var visit func(id string) error
	visit = func(id string) error {
		state[id] = visiting
		for _, dep := range nodes[id].Dependencies {
			switch state[dep] {
			case visiting:
				return fmt.Errorf("%w: dependency cycle involving %q", ErrInvalidGraph, id)
			case unvisited:
				if err := visit(dep); err != nil {
					return err
				}
			}
		}
		state[id] = visited
		return nil
	}
	for id := range nodes {
		if state[id] == unvisited {
			if err := visit(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func cloneNodeMap(nodes map[string]*TaskNode) map[string]*TaskNode {
	out := make(map[string]*TaskNode, len(nodes))
	for id, node := range nodes {
		copied := node.Clone()
		out[id] = &copied
	}
	return out
}
