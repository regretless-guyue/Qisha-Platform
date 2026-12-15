package longhorizon

import (
	"sort"
	"strings"
	"sync"
	"unicode"
)

// DefaultMemoryItems is the default maximum number of working-memory findings.
const DefaultMemoryItems = 64

// DefaultMemoryChars bounds the stored finding content (excluding metadata) so
// long-running sessions do not grow without limit.
const DefaultMemoryChars = 16000

// MemorySnapshot is the JSON-serializable state of a Memory.
type MemorySnapshot struct {
	Findings  []Finding `json:"findings"`
	MaxItems  int       `json:"max_items,omitempty"`
	CharLimit int       `json:"char_limit,omitempty"`
}

// Memory is a relevance-aware, bounded working memory for task findings.
// Compression removes duplicate findings, keeps the highest-relevance entries
// and trims the lowest-scoring entries until both the item and character
// budgets fit. It never drops the newest finding of the highest relevance.
type Memory struct {
	mu        sync.Mutex
	findings  []Finding
	maxItems  int
	charLimit int
}

// NewMemory returns a bounded working memory. A non-positive maxItems uses
// DefaultMemoryItems.
func NewMemory(maxItems int) *Memory {
	if maxItems <= 0 {
		maxItems = DefaultMemoryItems
	}
	return &Memory{maxItems: maxItems, charLimit: DefaultMemoryChars}
}

// Add inserts or merges a finding. Findings with the same non-empty ID, or the
// same trimmed content when IDs are empty, are merged: relevance is maximized,
// tags are unioned and an existing verified status/poc_ref is preserved.
func (m *Memory) Add(f Finding) Finding {
	if m == nil {
		return f.Clone()
	}
	f = f.Clone()
	if f.Relevance < 0 {
		f.Relevance = 0
	}
	if f.Relevance > 1 {
		f.Relevance = 1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.findings {
		existing := &m.findings[i]
		sameID := f.ID != "" && existing.ID == f.ID
		sameContent := f.ID == "" && existing.ID == "" && strings.TrimSpace(existing.Content) == strings.TrimSpace(f.Content)
		if !sameID && !sameContent {
			continue
		}
		if f.Relevance > existing.Relevance {
			existing.Relevance = f.Relevance
		}
		if existing.EvidenceLevel == "" && f.EvidenceLevel != "" {
			existing.EvidenceLevel = f.EvidenceLevel
		}
		if existing.PocRef == "" {
			existing.PocRef = f.PocRef
		}
		if existing.Status == "" {
			existing.Status = f.Status
		}
		existing.Tags = unionStrings(existing.Tags, f.Tags)
		if len(f.Content) > len(existing.Content) && strings.TrimSpace(f.Content) != "" {
			existing.Content = f.Content
		}
		return existing.Clone()
	}
	m.findings = append(m.findings, f)
	m.compressLocked()
	return f.Clone()
}

// All returns every finding in insertion order.
func (m *Memory) All() []Finding {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneFindings(m.findings)
}

// Compress deduplicates and prunes working memory and returns the retained
// findings (highest relevance first).
func (m *Memory) Compress() []Finding {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.compressLocked()
	out := cloneFindings(m.findings)
	sortFindingsByRelevance(out)
	return out
}

// Relevant returns at most limit findings ranked by query keyword overlap and
// their stored relevance. An empty query ranks by relevance only.
func (m *Memory) Relevant(query string, limit int) []Finding {
	if m == nil {
		return nil
	}
	if limit <= 0 {
		limit = 5
	}
	m.mu.Lock()
	all := cloneFindings(m.findings)
	m.mu.Unlock()

	type scored struct {
		f     Finding
		score float64
		order int
	}
	keywords := keywordSet(query)
	items := make([]scored, 0, len(all))
	for i, f := range all {
		score := f.Relevance
		if len(keywords) > 0 {
			words := keywordSet(f.Content + " " + strings.Join(f.Tags, " "))
			overlap := 0
			for k := range keywords {
				if _, ok := words[k]; ok {
					overlap++
				}
			}
			score = 0.7*(float64(overlap)/float64(len(keywords))) + 0.3*f.Relevance
		}
		items = append(items, scored{f: f, score: score, order: i})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score == items[j].score {
			return items[i].order < items[j].order
		}
		return items[i].score > items[j].score
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]Finding, 0, len(items))
	for _, item := range items {
		out = append(out, item.f.Clone())
	}
	return out
}

// SetCharLimit adjusts the content budget used by compression.
func (m *Memory) SetCharLimit(limit int) {
	if m == nil || limit <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.charLimit = limit
	m.compressLocked()
}

// Snapshot returns a deep copy of memory state.
func (m *Memory) Snapshot() MemorySnapshot {
	if m == nil {
		return MemorySnapshot{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return MemorySnapshot{Findings: cloneFindings(m.findings), MaxItems: m.maxItems, CharLimit: m.charLimit}
}

// Restore replaces memory state from a snapshot.
func (m *Memory) Restore(snap MemorySnapshot) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if snap.MaxItems > 0 {
		m.maxItems = snap.MaxItems
	}
	if snap.CharLimit > 0 {
		m.charLimit = snap.CharLimit
	}
	m.findings = cloneFindings(snap.Findings)
	m.compressLocked()
}

func (m *Memory) compressLocked() {
	// Deduplicate: prefer non-empty IDs, then trimmed content. Keep the most
	// informative verified entry when duplicates have the same identifier.
	seen := make(map[string]int, len(m.findings))
	deduped := make([]Finding, 0, len(m.findings))
	for _, f := range m.findings {
		key := strings.TrimSpace(f.ID)
		if key != "" {
			key = "id:" + key
		} else {
			key = "content:" + strings.Join(strings.Fields(strings.ToLower(f.Content)), " ")
		}
		if key == "content:" {
			continue
		}
		if idx, ok := seen[key]; ok {
			existing := &deduped[idx]
			if f.Relevance > existing.Relevance {
				existing.Relevance = f.Relevance
			}
			existing.Tags = unionStrings(existing.Tags, f.Tags)
			if existing.PocRef == "" {
				existing.PocRef = f.PocRef
			}
			if len(f.Content) > len(existing.Content) {
				existing.Content = f.Content
			}
			continue
		}
		seen[key] = len(deduped)
		deduped = append(deduped, f.Clone())
	}

	// Rank by relevance, then recency; retain the best within both budgets.
	type indexed struct {
		f     Finding
		order int
	}
	ranked := make([]indexed, len(deduped))
	for i, f := range deduped {
		ranked[i] = indexed{f: f, order: i}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].f.Relevance != ranked[j].f.Relevance {
			return ranked[i].f.Relevance > ranked[j].f.Relevance
		}
		return ranked[i].order > ranked[j].order
	})
	if m.maxItems > 0 && len(ranked) > m.maxItems {
		ranked = ranked[:m.maxItems]
	}
	// The character budget counts content bytes. When even the single top
	// finding is larger than the budget, keep a truncated copy so important
	// signal is never lost entirely.
	kept := make([]indexed, 0, len(ranked))
	used := 0
	for _, item := range ranked {
		size := len(item.f.Content)
		if m.charLimit > 0 && used+size > m.charLimit {
			if len(kept) == 0 {
				limit := m.charLimit
				if limit > size {
					limit = size
				}
				item.f.Content = truncateRunes(item.f.Content, limit)
				kept = append(kept, item)
			}
			continue
		}
		kept = append(kept, item)
		used += size
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].order < kept[j].order })
	m.findings = make([]Finding, len(kept))
	for i := range kept {
		m.findings[i] = kept[i].f.Clone()
	}
}

func truncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	// Byte-limit truncation may cut a UTF-8 rune; step back to a valid prefix.
	cut := limit
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func sortFindingsByRelevance(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].Relevance > findings[j].Relevance })
}

func cloneFindings(in []Finding) []Finding {
	if in == nil {
		return nil
	}
	out := make([]Finding, len(in))
	for i := range in {
		out[i] = in[i].Clone()
	}
	return out
}

func unionStrings(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, value := range list {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			out = append(out, value)
		}
	}
	return out
}

func keywordSet(s string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, field := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
	}) {
		if len(field) > 0 {
			out[field] = struct{}{}
		}
	}
	return out
}
