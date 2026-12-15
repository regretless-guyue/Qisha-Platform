package knowledge

import (
	"testing"

	"github.com/Autumn-27/artex/core/orchestrator"
)

func TestLookupMappings(t *testing.T) {
	for _, key := range []string{"domain", "Host", " credential ", "data_flow"} {
		m, ok := Lookup(key)
		if !ok || len(m.STRIDE) == 0 || len(m.ATTACK) == 0 || len(m.D3FEND) == 0 {
			t.Fatalf("incomplete mapping for %q: %+v", key, m)
		}
	}
	if _, ok := Lookup("unknown-kind"); ok {
		t.Fatal("unknown mapping should not exist")
	}
}

func TestFindChainsScoresAndFilters(t *testing.T) {
	snap := orchestrator.KnowledgeSnapshot{
		Nodes: []orchestrator.KnowledgeNode{
			{ID: "a", Type: "asset", Props: map[string]any{"kind": "domain"}},
			{ID: "b", Type: "asset", Props: map[string]any{"kind": "host"}},
			{ID: "c", Type: "finding", Props: map[string]any{"kind": "finding", "severity": "critical"}},
			{ID: "d", Type: "asset", Props: map[string]any{"kind": "database"}},
			{ID: "orphan", Type: "other"},
		},
		Edges: []orchestrator.KnowledgeEdge{
			{ID: "e1", Type: "exposes", From: "a", To: "b"},
			{ID: "e2", Type: "hosts", From: "b", To: "c"},
			{ID: "e3", Type: "data_flow", From: "c", To: "d", Props: map[string]any{"cross_data_flow": true}},
			{ID: "e4", Type: "can_reach", From: "a", To: "a"},
		},
	}
	chains := FindChains(snap, ChainOptions{MaxDepth: 4})
	if len(chains) == 0 {
		t.Fatal("expected attack chains")
	}
	top := chains[0]
	if !top.CrossDataFlow || top.Score <= 0 || len(top.NodeIDs) < 2 {
		t.Fatalf("top chain should be cross-data-flow and scored: %+v", top)
	}
	if top.ID != "a>b>c>d" {
		t.Fatalf("unexpected top chain %q", top.ID)
	}
	for _, c := range chains {
		for i := 1; i < len(c.NodeIDs); i++ {
			if c.NodeIDs[i] == c.NodeIDs[i-1] {
				t.Fatalf("cycle should be excluded: %v", c.NodeIDs)
			}
		}
	}
	if got := FindChains(snap, ChainOptions{MinScore: 10000}); len(got) != 0 {
		t.Fatalf("min score filter failed: %+v", got)
	}
	if got := FindChains(snap, ChainOptions{StartTypes: []string{"missing"}}); len(got) != 0 {
		t.Fatalf("start type filter failed: %+v", got)
	}
	if risk := nodeRisk(orchestrator.KnowledgeNode{Props: map[string]any{"criticality": float64(4)}}); risk != 4 {
		t.Fatalf("criticality mapping failed: %v", risk)
	}
}

func TestFindChainsDeterministicAndBounded(t *testing.T) {
	snap := orchestrator.KnowledgeSnapshot{}
	for i := 0; i < 30; i++ {
		snap.Nodes = append(snap.Nodes, orchestrator.KnowledgeNode{ID: string(rune('a' + i)), Type: "asset"})
	}
	for i := 0; i < 29; i++ {
		snap.Edges = append(snap.Edges, orchestrator.KnowledgeEdge{ID: "e" + string(rune('a'+i)), Type: "can_reach", From: string(rune('a' + i)), To: string(rune('a' + i + 1))})
	}
	a := FindChains(snap, ChainOptions{MaxDepth: 2})
	b := FindChains(snap, ChainOptions{MaxDepth: 2})
	if len(a) != len(b) {
		t.Fatalf("non-deterministic chain count: %d vs %d", len(a), len(b))
	}
	if len(a) > 200 {
		t.Fatalf("chain cap exceeded: %d", len(a))
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatalf("non-deterministic ordering at %d", i)
		}
	}
}
