package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Autumn-27/artex/core/orchestrator"
)

// PostgresStore is the PostgreSQL mapping of RedAmon's graph_db model. It
// stores node/edge properties as JSONB, which keeps the graph schema portable
// and avoids a Neo4j runtime dependency.
type PostgresStore struct {
	DB *sql.DB
}

const schemaNodes = `
CREATE TABLE IF NOT EXISTS qisha_graph_nodes (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    props JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
)`

const schemaEdges = `
CREATE TABLE IF NOT EXISTS qisha_graph_edges (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL,
    src_id TEXT NOT NULL REFERENCES qisha_graph_nodes(id) ON DELETE CASCADE,
    dst_id TEXT NOT NULL REFERENCES qisha_graph_nodes(id) ON DELETE CASCADE,
    props JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL
)`

func (s *PostgresStore) EnsureSchema(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return errors.New("postgres graph store: database is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := s.DB.ExecContext(ctx, schemaNodes); err != nil {
		return fmt.Errorf("create qisha graph nodes table: %w", err)
	}
	if _, err := s.DB.ExecContext(ctx, schemaEdges); err != nil {
		return fmt.Errorf("create qisha graph edges table: %w", err)
	}
	return nil
}

// Save upserts all nodes and edges in one transaction. Edges are inserted
// after nodes so foreign keys are satisfied.
func (s *PostgresStore) Save(ctx context.Context, snapshot orchestrator.KnowledgeSnapshot) error {
	if s == nil || s.DB == nil {
		return errors.New("postgres graph store: database is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin graph save: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, node := range snapshot.Nodes {
		props, err := json.Marshal(node.Props)
		if err != nil {
			return fmt.Errorf("marshal node %s properties: %w", node.ID, err)
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO qisha_graph_nodes (id, type, label, props, created_at, updated_at)
VALUES ($1, $2, $3, $4::jsonb, $5, $6)
ON CONFLICT (id) DO UPDATE SET
    type = EXCLUDED.type,
    label = EXCLUDED.label,
    props = EXCLUDED.props,
    updated_at = EXCLUDED.updated_at`, node.ID, node.Type, node.Label, string(props), node.CreatedAt, node.UpdatedAt)
		if err != nil {
			return fmt.Errorf("upsert graph node %s: %w", node.ID, err)
		}
	}
	for _, edge := range snapshot.Edges {
		props, err := json.Marshal(edge.Props)
		if err != nil {
			return fmt.Errorf("marshal edge %s properties: %w", edge.ID, err)
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO qisha_graph_edges (id, type, src_id, dst_id, props, created_at)
VALUES ($1, $2, $3, $4, $5::jsonb, $6)
ON CONFLICT (id) DO UPDATE SET
    type = EXCLUDED.type,
    src_id = EXCLUDED.src_id,
    dst_id = EXCLUDED.dst_id,
    props = EXCLUDED.props`, edge.ID, edge.Type, edge.From, edge.To, string(props), edge.CreatedAt)
		if err != nil {
			return fmt.Errorf("upsert graph edge %s: %w", edge.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit graph save: %w", err)
	}
	return nil
}

// Load reads the persisted snapshot back into the generic graph shape.
func (s *PostgresStore) Load(ctx context.Context) (orchestrator.KnowledgeSnapshot, error) {
	if s == nil || s.DB == nil {
		return orchestrator.KnowledgeSnapshot{}, errors.New("postgres graph store: database is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	out := orchestrator.KnowledgeSnapshot{}
	nodeRows, err := s.DB.QueryContext(ctx, `
SELECT id, type, label, props, created_at, updated_at
FROM qisha_graph_nodes ORDER BY id`)
	if err != nil {
		return out, fmt.Errorf("list graph nodes: %w", err)
	}
	defer nodeRows.Close()
	for nodeRows.Next() {
		var node orchestrator.KnowledgeNode
		var props []byte
		if err := nodeRows.Scan(&node.ID, &node.Type, &node.Label, &props, &node.CreatedAt, &node.UpdatedAt); err != nil {
			return out, fmt.Errorf("scan graph node: %w", err)
		}
		if len(props) > 0 {
			if err := json.Unmarshal(props, &node.Props); err != nil {
				return out, fmt.Errorf("decode node %s properties: %w", node.ID, err)
			}
		}
		out.Nodes = append(out.Nodes, node)
	}
	if err := nodeRows.Err(); err != nil {
		return out, fmt.Errorf("iterate graph nodes: %w", err)
	}
	edgeRows, err := s.DB.QueryContext(ctx, `
SELECT id, type, src_id, dst_id, props, created_at
FROM qisha_graph_edges ORDER BY id`)
	if err != nil {
		return out, fmt.Errorf("list graph edges: %w", err)
	}
	defer edgeRows.Close()
	for edgeRows.Next() {
		var edge orchestrator.KnowledgeEdge
		var props []byte
		if err := edgeRows.Scan(&edge.ID, &edge.Type, &edge.From, &edge.To, &props, &edge.CreatedAt); err != nil {
			return out, fmt.Errorf("scan graph edge: %w", err)
		}
		if len(props) > 0 {
			if err := json.Unmarshal(props, &edge.Props); err != nil {
				return out, fmt.Errorf("decode edge %s properties: %w", edge.ID, err)
			}
		}
		out.Edges = append(out.Edges, edge)
	}
	if err := edgeRows.Err(); err != nil {
		return out, fmt.Errorf("iterate graph edges: %w", err)
	}
	return out, nil
}
