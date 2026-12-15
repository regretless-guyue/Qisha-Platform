// Package knowledge maps attack-surface graph entities to defensive and
// offensive frameworks (STRIDE, MITRE ATT&CK, D3FEND) and finds multi-step
// attack chains across the graph. It is the rule-based part of Qisha's
// hybrid rules + LLM + retrieval knowledge layer; no LLM or external service is
// required to run it.
package knowledge

import (
	"sort"
	"strings"

	"github.com/Autumn-27/artex/core/orchestrator"
)

// Mapping links one knowledge/technique key to the three frameworks.
type Mapping struct {
	STRIDE []string `json:"stride,omitempty"`
	ATTACK []string `json:"attack,omitempty"`
	D3FEND []string `json:"d3fend,omitempty"`
}

// Mappings covers common attack-surface entity kinds and edge semantics.
// Keys are normalized to lower case.
var Mappings = map[string]Mapping{
	"domain":        {STRIDE: []string{"Spoofing", "Information Disclosure"}, ATTACK: []string{"T1590.001", "T1583.001"}, D3FEND: []string{"D3-AL", "D3-DN"}},
	"subdomain":     {STRIDE: []string{"Spoofing"}, ATTACK: []string{"T1590.001"}, D3FEND: []string{"D3-AL", "D3-DN"}},
	"host":          {STRIDE: []string{"Information Disclosure", "Denial of Service"}, ATTACK: []string{"T1018", "T1595"}, D3FEND: []string{"D3-NTA", "D3-HD"}},
	"service":       {STRIDE: []string{"Spoofing", "Tampering"}, ATTACK: []string{"T1046", "T1190"}, D3FEND: []string{"D3-SV", "D3-NTA"}},
	"port":          {STRIDE: []string{"Information Disclosure"}, ATTACK: []string{"T1046"}, D3FEND: []string{"D3-NTA"}},
	"url":           {STRIDE: []string{"Tampering", "Information Disclosure"}, ATTACK: []string{"T1190"}, D3FEND: []string{"D3-WAF", "D3-PA"}},
	"endpoint":      {STRIDE: []string{"Tampering", "Elevation of Privilege"}, ATTACK: []string{"T1190", "T1059"}, D3FEND: []string{"D3-WAF", "D3-PA"}},
	"api":           {STRIDE: []string{"Tampering", "Repudiation"}, ATTACK: []string{"T1190"}, D3FEND: []string{"D3-API", "D3-WAF"}},
	"credential":    {STRIDE: []string{"Spoofing", "Elevation of Privilege"}, ATTACK: []string{"T1078", "T1552"}, D3FEND: []string{"D3-CR", "D3-AUTH"}},
	"identity":      {STRIDE: []string{"Spoofing", "Elevation of Privilege"}, ATTACK: []string{"T1078"}, D3FEND: []string{"D3-AUTH", "D3-CR"}},
	"workstation":   {STRIDE: []string{"Tampering", "Elevation of Privilege"}, ATTACK: []string{"T1021", "T1059"}, D3FEND: []string{"D3-EI", "D3-PSA"}},
	"server":        {STRIDE: []string{"Tampering", "Denial of Service"}, ATTACK: []string{"T1190", "T1021"}, D3FEND: []string{"D3-NTA", "D3-PSA"}},
	"database":      {STRIDE: []string{"Information Disclosure", "Tampering"}, ATTACK: []string{"T1213", "T1005"}, D3FEND: []string{"D3-DLP", "D3-DB"}},
	"data_store":    {STRIDE: []string{"Information Disclosure", "Tampering"}, ATTACK: []string{"T1213", "T1005"}, D3FEND: []string{"D3-DLP", "D3-DB"}},
	"finding":       {STRIDE: []string{"Tampering"}, ATTACK: []string{"T1190"}, D3FEND: []string{"D3-PA"}},
	"vulnerability": {STRIDE: []string{"Tampering"}, ATTACK: []string{"T1190"}, D3FEND: []string{"D3-PA"}},
	"data_flow":     {STRIDE: []string{"Information Disclosure"}, ATTACK: []string{"T1213"}, D3FEND: []string{"D3-DLP"}},
	"can_reach":     {STRIDE: []string{"Spoofing", "Elevation of Privilege"}, ATTACK: []string{"T1021"}, D3FEND: []string{"D3-NTA", "D3-AUTH"}},
	"trusts":        {STRIDE: []string{"Spoofing", "Elevation of Privilege"}, ATTACK: []string{"T1078"}, D3FEND: []string{"D3-AUTH"}},
	"executes_on":   {STRIDE: []string{"Elevation of Privilege", "Tampering"}, ATTACK: []string{"T1059", "T1204"}, D3FEND: []string{"D3-EI", "D3-PSA"}},
	"exposes":       {STRIDE: []string{"Information Disclosure"}, ATTACK: []string{"T1595"}, D3FEND: []string{"D3-NTA"}},
	"hosts":         {STRIDE: []string{"Tampering"}, ATTACK: []string{"T1190"}, D3FEND: []string{"D3-NTA"}},
	"authenticates": {STRIDE: []string{"Spoofing"}, ATTACK: []string{"T1078"}, D3FEND: []string{"D3-AUTH"}},
}

// Lookup returns the framework mapping for a normalized key.
func Lookup(key string) (Mapping, bool) {
	m, ok := Mappings[strings.ToLower(strings.TrimSpace(key))]
	return m, ok
}

// Chain is a scored multi-step attack path across the graph.
type Chain struct {
	ID            string                       `json:"id"`
	NodeIDs       []string                     `json:"node_ids"`
	EdgeTypes     []string                     `json:"edge_types"`
	Score         float64                      `json:"score"`
	STRIDE        []string                     `json:"stride"`
	ATTACK        []string                     `json:"attack"`
	D3FEND        []string                     `json:"d3fend"`
	CrossDataFlow bool                         `json:"cross_data_flow"`
	Nodes         []orchestrator.KnowledgeNode `json:"nodes,omitempty"`
}

// ChainOptions bounds path enumeration.
type ChainOptions struct {
	MaxDepth   int
	MinScore   float64
	StartTypes []string
}

func defaultOptions(opts ChainOptions) ChainOptions {
	if opts.MaxDepth <= 0 || opts.MaxDepth > 12 {
		opts.MaxDepth = 6
	}
	if opts.MinScore <= 0 {
		opts.MinScore = 1
	}
	if len(opts.StartTypes) == 0 {
		opts.StartTypes = []string{"asset"}
	}
	return opts
}

func nodeRisk(n orchestrator.KnowledgeNode) float64 {
	if n.Props != nil {
		if v, ok := n.Props["risk"].(string); ok {
			switch strings.ToLower(v) {
			case "critical":
				return 5
			case "high":
				return 4
			case "medium":
				return 2.5
			case "low":
				return 1
			}
		}
		if sev, ok := n.Props["severity"].(string); ok {
			switch strings.ToLower(sev) {
			case "critical":
				return 5
			case "high":
				return 4
			case "medium":
				return 2.5
			case "low":
				return 1
			}
		}
		if v, ok := n.Props["criticality"]; ok {
			if f, ok := toFloat(v); ok {
				return f
			}
		}
	}
	return 1
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case bool:
		if n {
			return 3, true
		}
		return 1, true
	default:
		return 0, false
	}
}

func nodeMapping(n orchestrator.KnowledgeNode) []Mapping {
	out := make([]Mapping, 0, 3)
	if n.Props != nil {
		if kind, ok := n.Props["kind"].(string); ok {
			if m, found := Lookup(kind); found {
				out = append(out, m)
			}
		}
		if cat, ok := n.Props["category"].(string); ok {
			if m, found := Lookup(cat); found {
				out = append(out, m)
			}
		}
	}
	if m, found := Lookup(n.Type); found {
		out = append(out, m)
	}
	return out
}

func edgeMapping(edgeType string) []Mapping {
	if m, ok := Lookup(edgeType); ok {
		return []Mapping{m}
	}
	return nil
}

// FindChains enumerates simple paths up to MaxDepth from start nodes. A path
// qualifies when it has at least two edges or ends at a high-risk/high-value
// node. Scores combine node risk, edge count and cross-data-flow steps; ties
// are broken deterministically. The result is bounded to 200 chains.
func FindChains(snapshot orchestrator.KnowledgeSnapshot, opts ChainOptions) []Chain {
	opts = defaultOptions(opts)
	nodes := make(map[string]orchestrator.KnowledgeNode, len(snapshot.Nodes))
	outgoing := make(map[string][]orchestrator.KnowledgeEdge)
	for _, n := range snapshot.Nodes {
		nodes[n.ID] = n
	}
	for _, e := range snapshot.Edges {
		if _, ok := nodes[e.From]; !ok {
			continue
		}
		if _, ok := nodes[e.To]; !ok {
			continue
		}
		outgoing[e.From] = append(outgoing[e.From], e)
	}
	for id := range outgoing {
		sort.Slice(outgoing[id], func(i, j int) bool { return outgoing[id][i].ID < outgoing[id][j].ID })
	}
	startSet := make(map[string]bool)
	for _, t := range opts.StartTypes {
		startSet[strings.ToLower(t)] = true
	}
	var starts []string
	for _, n := range snapshot.Nodes {
		key := strings.ToLower(n.Type)
		if n.Props != nil {
			if kind, ok := n.Props["kind"].(string); ok && startSet[strings.ToLower(kind)] {
				starts = append(starts, n.ID)
				continue
			}
		}
		if startSet[key] {
			starts = append(starts, n.ID)
		}
	}
	sort.Strings(starts)
	seen := make(map[string]bool)
	var chains []Chain
	var walk func(current string, pathNodes []string, pathEdges []orchestrator.KnowledgeEdge, visited map[string]bool)
	walk = func(current string, pathNodes []string, pathEdges []orchestrator.KnowledgeEdge, visited map[string]bool) {
		if len(chains) >= 200 || len(pathEdges) > opts.MaxDepth {
			return
		}
		if len(pathEdges) >= 2 || (len(pathEdges) >= 1 && nodeRisk(nodes[current]) >= 3) {
			key := strings.Join(pathNodes, ">")
			if !seen[key] {
				seen[key] = true
				chain := buildChain(pathNodes, pathEdges, nodes)
				if chain.Score >= opts.MinScore {
					chains = append(chains, chain)
				}
			}
		}
		if len(pathEdges) >= opts.MaxDepth {
			return
		}
		for _, e := range outgoing[current] {
			if visited[e.To] {
				continue
			}
			visited[e.To] = true
			walk(e.To, append(append([]string(nil), pathNodes...), e.To), append(append([]orchestrator.KnowledgeEdge(nil), pathEdges...), e), visited)
			delete(visited, e.To)
		}
	}
	for _, start := range starts {
		visited := map[string]bool{start: true}
		walk(start, []string{start}, nil, visited)
	}
	sort.Slice(chains, func(i, j int) bool {
		if chains[i].Score == chains[j].Score {
			return chains[i].ID < chains[j].ID
		}
		return chains[i].Score > chains[j].Score
	})
	if len(chains) > 200 {
		chains = chains[:200]
	}
	return chains
}

func buildChain(nodeIDs []string, edges []orchestrator.KnowledgeEdge, nodes map[string]orchestrator.KnowledgeNode) Chain {
	chain := Chain{ID: strings.Join(nodeIDs, ">"), NodeIDs: append([]string(nil), nodeIDs...)}
	stride, attack, d3 := map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(m Mapping) {
		for _, v := range m.STRIDE {
			stride[v] = true
		}
		for _, v := range m.ATTACK {
			attack[v] = true
		}
		for _, v := range m.D3FEND {
			d3[v] = true
		}
	}
	score := 0.0
	for _, id := range nodeIDs {
		n := nodes[id]
		chain.Nodes = append(chain.Nodes, n)
		score += nodeRisk(n)
		for _, m := range nodeMapping(n) {
			add(m)
		}
	}
	for _, e := range edges {
		chain.EdgeTypes = append(chain.EdgeTypes, e.Type)
		score += 1.5
		for _, m := range edgeMapping(e.Type) {
			add(m)
		}
		switch strings.ToLower(e.Type) {
		case "data_flow", "sends_data", "query", "replicates", "exfiltrates":
			chain.CrossDataFlow = true
			score += 3
		}
		if e.Props != nil {
			if v, ok := e.Props["cross_data_flow"].(bool); ok && v {
				chain.CrossDataFlow = true
				score += 3
			}
		}
	}
	if chain.CrossDataFlow {
		score += 2
	}
	chain.Score = score
	chain.STRIDE = sortedKeys(stride)
	chain.ATTACK = sortedKeys(attack)
	chain.D3FEND = sortedKeys(d3)
	return chain
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
