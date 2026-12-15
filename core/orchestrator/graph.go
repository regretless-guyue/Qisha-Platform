package orchestrator

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// KnowledgeNode is a node in the shared knowledge / attack-chain graph.
type KnowledgeNode struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Label     string         `json:"label"`
	Props     map[string]any `json:"props,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// KnowledgeEdge is a directed relationship between two knowledge nodes.
type KnowledgeEdge struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	From      string         `json:"from"`
	To        string         `json:"to"`
	Props     map[string]any `json:"props,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// KnowledgeSnapshot is the serialisable graph state.
type KnowledgeSnapshot struct {
	Nodes []KnowledgeNode `json:"nodes"`
	Edges []KnowledgeEdge `json:"edges"`
}

// KnowledgeGraph is a concurrency-safe in-memory knowledge graph. Persistence
// is provided by the surrounding host; this type is the shared interface used
// by the orchestrator and agents.
type KnowledgeGraph struct {
	mu    sync.RWMutex
	nodes map[string]KnowledgeNode
	edges map[string]KnowledgeEdge
	seq   int
	now   func() time.Time
}

func NewKnowledgeGraph() *KnowledgeGraph {
	return &KnowledgeGraph{
		nodes: make(map[string]KnowledgeNode),
		edges: make(map[string]KnowledgeEdge),
		now:   func() time.Time { return time.Now().UTC() },
	}
}

func (g *KnowledgeGraph) UpsertNode(node KnowledgeNode) (KnowledgeNode, error) {
	if g == nil {
		return KnowledgeNode{}, errors.New("knowledge graph is nil")
	}
	if node.Type == "" {
		return KnowledgeNode{}, errors.New("knowledge node type is required")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if node.ID == "" {
		g.seq++
		node.ID = fmt.Sprintf("kn-%d", g.seq)
	}
	if old, ok := g.nodes[node.ID]; ok {
		if node.CreatedAt.IsZero() {
			node.CreatedAt = old.CreatedAt
		}
		if node.Props == nil {
			node.Props = copyMap(old.Props)
		}
		node.UpdatedAt = now
	} else {
		if node.CreatedAt.IsZero() {
			node.CreatedAt = now
		}
		node.UpdatedAt = now
	}
	node.Props = copyMap(node.Props)
	g.nodes[node.ID] = node
	return cloneNode(node), nil
}

func (g *KnowledgeGraph) AddEdge(edge KnowledgeEdge) (KnowledgeEdge, error) {
	if g == nil {
		return KnowledgeEdge{}, errors.New("knowledge graph is nil")
	}
	if edge.Type == "" {
		return KnowledgeEdge{}, errors.New("knowledge edge type is required")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.nodes[edge.From]; !ok {
		return KnowledgeEdge{}, fmt.Errorf("edge from unknown node %q", edge.From)
	}
	if _, ok := g.nodes[edge.To]; !ok {
		return KnowledgeEdge{}, fmt.Errorf("edge to unknown node %q", edge.To)
	}
	if edge.ID == "" {
		g.seq++
		edge.ID = fmt.Sprintf("ke-%d", g.seq)
	}
	if _, exists := g.edges[edge.ID]; exists {
		return KnowledgeEdge{}, fmt.Errorf("edge %q already exists", edge.ID)
	}
	if edge.CreatedAt.IsZero() {
		edge.CreatedAt = g.now()
	}
	edge.Props = copyMap(edge.Props)
	g.edges[edge.ID] = edge
	return cloneEdge(edge), nil
}

func (g *KnowledgeGraph) Node(id string) (KnowledgeNode, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	node, ok := g.nodes[id]
	return cloneNode(node), ok
}

func (g *KnowledgeGraph) NodesByType(nodeType string) []KnowledgeNode {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]KnowledgeNode, 0)
	for _, node := range g.nodes {
		if node.Type == nodeType {
			out = append(out, cloneNode(node))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (g *KnowledgeGraph) Snapshot() KnowledgeSnapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()
	nodes := make([]KnowledgeNode, 0, len(g.nodes))
	for _, node := range g.nodes {
		nodes = append(nodes, cloneNode(node))
	}
	edges := make([]KnowledgeEdge, 0, len(g.edges))
	for _, edge := range g.edges {
		edges = append(edges, cloneEdge(edge))
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	return KnowledgeSnapshot{Nodes: nodes, Edges: edges}
}

// Neighbors returns nodes connected to id, optionally filtered by edge type and
// direction ("out", "in", or "both").
func (g *KnowledgeGraph) Neighbors(id, edgeType, direction string) []KnowledgeNode {
	g.mu.RLock()
	defer g.mu.RUnlock()
	seen := make(map[string]bool)
	out := make([]KnowledgeNode, 0)
	add := func(nodeID string) {
		if seen[nodeID] {
			return
		}
		if node, ok := g.nodes[nodeID]; ok {
			seen[nodeID] = true
			out = append(out, cloneNode(node))
		}
	}
	for _, edge := range g.edges {
		if edgeType != "" && edge.Type != edgeType {
			continue
		}
		if direction == "" || direction == "both" || direction == "out" {
			if edge.From == id {
				add(edge.To)
			}
		}
		if direction == "" || direction == "both" || direction == "in" {
			if edge.To == id {
				add(edge.From)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func cloneNode(n KnowledgeNode) KnowledgeNode {
	n.Props = copyMap(n.Props)
	return n
}

func cloneEdge(e KnowledgeEdge) KnowledgeEdge {
	e.Props = copyMap(e.Props)
	return e
}

func copyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
