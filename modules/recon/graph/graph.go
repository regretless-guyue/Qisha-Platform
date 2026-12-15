// Package graph provides the attack-surface graph abstraction adapted from
// RedAmon's graph model. It stores nodes and relationships in memory through
// core/orchestrator.KnowledgeGraph and can persist the same snapshot to
// PostgreSQL with PostgresStore instead of requiring Neo4j.
package graph

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/orchestrator"
)

type Asset struct {
	ID       string
	Kind     string
	Value    string
	Source   string
	TaskID   string
	Metadata map[string]any
}

// Graph is the attack-surface graph facade.
type Graph struct {
	core *orchestrator.KnowledgeGraph
}

func NewGraph() *Graph {
	return &Graph{core: orchestrator.NewKnowledgeGraph()}
}

// UpsertAsset adds or updates an asset node. An asset ID is used directly as
// the node ID when supplied; otherwise a stable ID is generated from kind and
// value so repeated discoveries converge on one node.
func (g *Graph) UpsertAsset(asset Asset) (orchestrator.KnowledgeNode, error) {
	if g == nil || g.core == nil {
		return orchestrator.KnowledgeNode{}, errors.New("attack-surface graph is nil")
	}
	asset.Kind = strings.TrimSpace(asset.Kind)
	asset.Value = strings.TrimSpace(asset.Value)
	if asset.Kind == "" || asset.Value == "" {
		return orchestrator.KnowledgeNode{}, errors.New("asset kind and value are required")
	}
	if asset.ID == "" {
		asset.ID = "asset:" + asset.Kind + ":" + asset.Value
	}
	props := make(map[string]any, len(asset.Metadata)+4)
	for k, v := range asset.Metadata {
		props[k] = v
	}
	props["kind"] = asset.Kind
	props["value"] = asset.Value
	if asset.Source != "" {
		props["source"] = asset.Source
	}
	if asset.TaskID != "" {
		props["task_id"] = asset.TaskID
	}
	return g.core.UpsertNode(orchestrator.KnowledgeNode{
		ID:    asset.ID,
		Type:  "asset",
		Label: asset.Value,
		Props: props,
	})
}

// Relate creates a directed edge between two known nodes.
func (g *Graph) Relate(fromID, toID, relation string, props map[string]any) (orchestrator.KnowledgeEdge, error) {
	if g == nil || g.core == nil {
		return orchestrator.KnowledgeEdge{}, errors.New("attack-surface graph is nil")
	}
	if strings.TrimSpace(relation) == "" {
		return orchestrator.KnowledgeEdge{}, errors.New("relation is required")
	}
	return g.core.AddEdge(orchestrator.KnowledgeEdge{
		Type:  relation,
		From:  fromID,
		To:    toID,
		Props: props,
	})
}

// AddFinding records a finding node linked to an asset.
func (g *Graph) AddFinding(id, assetID, title, severity string, props map[string]any) (orchestrator.KnowledgeNode, error) {
	if strings.TrimSpace(title) == "" {
		return orchestrator.KnowledgeNode{}, errors.New("finding title is required")
	}
	if g == nil || g.core == nil {
		return orchestrator.KnowledgeNode{}, errors.New("attack-surface graph is nil")
	}
	if _, ok := g.core.Node(assetID); !ok {
		return orchestrator.KnowledgeNode{}, fmt.Errorf("finding asset %q does not exist", assetID)
	}
	if id == "" {
		id = "finding:" + assetID + ":" + title
	}
	nodeProps := map[string]any{"severity": severity, "asset_id": assetID}
	for k, v := range props {
		nodeProps[k] = v
	}
	node, err := g.core.UpsertNode(orchestrator.KnowledgeNode{ID: id, Type: "finding", Label: title, Props: nodeProps})
	if err != nil {
		return orchestrator.KnowledgeNode{}, err
	}
	_, err = g.core.AddEdge(orchestrator.KnowledgeEdge{
		ID:   "rel:" + id + ":" + assetID,
		Type: "found_on",
		From: id,
		To:   assetID,
	})
	if err != nil {
		return node, err
	}
	return node, nil
}

func (g *Graph) Snapshot() orchestrator.KnowledgeSnapshot {
	if g == nil || g.core == nil {
		return orchestrator.KnowledgeSnapshot{}
	}
	return g.core.Snapshot()
}

func (g *Graph) Node(id string) (orchestrator.KnowledgeNode, bool) {
	if g == nil || g.core == nil {
		return orchestrator.KnowledgeNode{}, false
	}
	return g.core.Node(id)
}

func (g *Graph) Neighbors(id, relation, direction string) []orchestrator.KnowledgeNode {
	if g == nil || g.core == nil {
		return nil
	}
	return g.core.Neighbors(id, relation, direction)
}

// Core exposes the underlying generic knowledge graph for stores/orchestrator.
func (g *Graph) Core() *orchestrator.KnowledgeGraph {
	if g == nil {
		return nil
	}
	return g.core
}
