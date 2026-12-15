package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Autumn-27/artex/core/knowledge"
	"github.com/Autumn-27/artex/core/orchestrator"
)

// Store is the persistence interface shared by the PostgreSQL implementation
// and future Neo4j adapters. The graph domain never depends on a specific
// backend.
type Store interface {
	EnsureSchema(ctx context.Context) error
	Save(ctx context.Context, snapshot orchestrator.KnowledgeSnapshot) error
	Load(ctx context.Context) (orchestrator.KnowledgeSnapshot, error)
}

var _ Store = (*PostgresStore)(nil)

// Neo4jStore is the reserved interface for a drop-in Neo4j backend. It is not
// wired to a driver in this repository; callers can provide an implementation
// without changing the Graph/Knowledge APIs.
type Neo4jStore interface {
	Store
	Cypher(ctx context.Context, query string, params map[string]any) ([]map[string]any, error)
}

// FindAttackChains runs the rules-based knowledge chain analysis on the current
// attack-surface snapshot.
func (g *Graph) FindAttackChains(maxDepth int) []knowledge.Chain {
	if g == nil || g.core == nil {
		return nil
	}
	return knowledge.FindChains(g.Snapshot(), knowledge.ChainOptions{MaxDepth: maxDepth})
}

// ReachableQuery is a representative recursive CTE. PostgresStore.Reachable
// uses the parameterized form for production; the constant is exported so
// integrations can inspect or adapt the traversal semantics.
const ReachableQuery = `
WITH RECURSIVE reachable(id, depth, path) AS (
    SELECT $1::text, 0, ARRAY[$1::text]
    UNION ALL
    SELECT e.dst_id, r.depth + 1, r.path || e.dst_id
    FROM qisha_graph_edges e
    JOIN reachable r ON e.src_id = r.id
    WHERE r.depth < $2 AND NOT (e.dst_id = ANY(r.path))
)
SELECT DISTINCT n.id, n.type, n.label, n.props, n.created_at, n.updated_at
FROM reachable r
JOIN qisha_graph_nodes n ON n.id = r.id
ORDER BY n.id`

// Reachable returns nodes reachable from startID within maxDepth using a
// recursive CTE. It is the PostgreSQL equivalent of a bounded Neo4j variable
// length path query and avoids walking the graph in application memory.
func (s *PostgresStore) Reachable(ctx context.Context, startID string, maxDepth int) ([]orchestrator.KnowledgeNode, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("postgres graph store: database is not configured")
	}
	if startID == "" {
		return nil, errors.New("postgres graph store: start node is required")
	}
	if maxDepth <= 0 {
		maxDepth = 4
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.DB.QueryContext(ctx, ReachableQuery, startID, maxDepth)
	if err != nil {
		return nil, fmt.Errorf("query reachable nodes: %w", err)
	}
	defer rows.Close()
	var out []orchestrator.KnowledgeNode
	for rows.Next() {
		node, err := scanGraphNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reachable nodes: %w", err)
	}
	return out, nil
}

// scanGraphNode scans the standard six-column graph node projection.
func scanGraphNode(rows *sql.Rows) (orchestrator.KnowledgeNode, error) {
	var node orchestrator.KnowledgeNode
	var props []byte
	if err := rows.Scan(&node.ID, &node.Type, &node.Label, &props, &node.CreatedAt, &node.UpdatedAt); err != nil {
		return node, fmt.Errorf("scan graph node: %w", err)
	}
	if len(props) > 0 {
		if err := json.Unmarshal(props, &node.Props); err != nil {
			return node, fmt.Errorf("decode node %s properties: %w", node.ID, err)
		}
	}
	return node, nil
}
