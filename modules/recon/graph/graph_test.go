package graph

import (
	"testing"

	"github.com/Autumn-27/artex/core/orchestrator"
)

func TestGraphUpsertRelateAndAnalysis(t *testing.T) {
	g := NewGraph()
	a, err := g.UpsertAsset(Asset{Kind: "domain", Value: "example.local", Source: "recon", TaskID: "t1", Metadata: map[string]any{"owner": "ops"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "asset:domain:example.local" || a.Props["source"] != "recon" {
		t.Fatalf("unexpected asset: %+v", a)
	}
	a2, _ := g.UpsertAsset(Asset{Kind: "domain", Value: "example.local"})
	if a2.ID != a.ID {
		t.Fatal("repeated asset discovery must converge")
	}
	b, err := g.UpsertAsset(Asset{ID: "host-1", Kind: "host", Value: "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Relate(a.ID, b.ID, "resolves_to", map[string]any{"confidence": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Relate(a.ID, b.ID, "", nil); err == nil {
		t.Fatal("empty relation should fail")
	}
	if _, err := g.AddFinding("f1", "missing", "title", "high", nil); err == nil {
		t.Fatal("finding on missing asset should fail")
	}
	if _, err := g.AddFinding("f1", b.ID, "open port", "high", map[string]any{"port": 22}); err != nil {
		t.Fatal(err)
	}
	if got := g.Neighbors(b.ID, "found_on", "in"); len(got) != 1 || got[0].ID != "f1" {
		t.Fatalf("unexpected finding neighbors: %+v", got)
	}
	c, err := g.UpsertAsset(Asset{Kind: "database", Value: "pg-prod"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Relate(b.ID, c.ID, "can_reach", map[string]any{"cross_data_flow": true}); err != nil {
		t.Fatal(err)
	}
	if chains := g.FindAttackChains(4); len(chains) == 0 {
		t.Fatal("expected at least one analytic chain")
	}
	if g.Core() == nil || len(g.Snapshot().Nodes) != 4 {
		t.Fatalf("snapshot incomplete: %+v", g.Snapshot())
	}
}

func TestGraphValidation(t *testing.T) {
	var nilGraph *Graph
	if _, err := nilGraph.UpsertAsset(Asset{Kind: "host", Value: "x"}); err == nil {
		t.Fatal("nil graph should fail")
	}
	g := NewGraph()
	if _, err := g.UpsertAsset(Asset{Kind: "", Value: "x"}); err == nil {
		t.Fatal("missing kind should fail")
	}
	if _, err := g.UpsertAsset(Asset{Kind: "host", Value: " "}); err == nil {
		t.Fatal("missing value should fail")
	}
	if _, err := g.AddFinding("f", "asset", "", "low", nil); err == nil {
		t.Fatal("missing finding title should fail")
	}
	if g.Node("missing"); false {
		t.Fatal("unreachable")
	}
	if _, ok := g.Node("missing"); ok {
		t.Fatal("unexpected node")
	}
	if len(g.Neighbors("missing", "", "")) != 0 {
		t.Fatal("neighbors of missing node should be empty")
	}
}

func TestPostgresStoreGuards(t *testing.T) {
	var s *PostgresStore
	if err := s.EnsureSchema(nil); err == nil {
		t.Fatal("nil store should fail")
	}
	if err := s.Save(nil, orchestrator.KnowledgeSnapshot{}); err == nil {
		t.Fatal("nil db should fail")
	}
	if _, err := s.Load(nil); err == nil {
		t.Fatal("nil db load should fail")
	}
	if _, err := s.Reachable(nil, "", 1); err == nil {
		t.Fatal("nil db reachable should fail")
	}
	if ReachableQuery == "" {
		t.Fatal("recursive CTE should be present")
	}
}
