package armor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// wordingData is embedded so the armor package stays a single deployable unit.
//
//go:embed data/wording_map.json
var wordingData []byte

type wordingItem struct {
	Term string `json:"term"`
	To   string `json:"to"`
	Note string `json:"note"`
}

type wordingGroup struct {
	Label string        `json:"label"`
	Items []wordingItem `json:"items"`
}

type wordingFile struct {
	Groups map[string]json.RawMessage `json:"groups"`
}

// WordingLibrary is the parsed phrase table.
type WordingLibrary struct {
	Groups map[string]wordingGroup
	// GroupOrder is the stable order in which groups first appear in the file.
	GroupOrder []string
}

var (
	defaultWording    *WordingLibrary
	defaultWordingErr error
	wordingOnce       sync.Once
)

// LoadWordingLibrary parses the embedded wording map once. The result is
// shared and read-only; callers copy the slices they need.
func LoadWordingLibrary() (*WordingLibrary, error) {
	wordingOnce.Do(func() {
		var f wordingFile
		if err := json.Unmarshal(wordingData, &f); err != nil {
			defaultWordingErr = fmt.Errorf("parse embedded wording map: %w", err)
			return
		}
		lib := &WordingLibrary{Groups: map[string]wordingGroup{}}
		for name, raw := range f.Groups {
			if name == "sample_ids" || name == "_meta" {
				continue
			}
			var g wordingGroup
			if err := json.Unmarshal(raw, &g); err != nil {
				// Non-group entries such as sample_ids are skipped above; anything else
				// that does not parse as a wording group is a broken data file.
				defaultWordingErr = fmt.Errorf("parse wording group %q: %w", name, err)
				return
			}
			if len(g.Items) == 0 {
				continue
			}
			lib.Groups[name] = g
		}
		lib.GroupOrder = make([]string, 0, len(lib.Groups))
		for name := range lib.Groups {
			lib.GroupOrder = append(lib.GroupOrder, name)
		}
		sort.Strings(lib.GroupOrder)
		defaultWording = lib
	})
	return defaultWording, defaultWordingErr
}

// lowerASCII folds only ASCII uppercase letters. Unlike strings.ToLower it
// never changes the byte length of the string, so byte offsets found in the
// folded copy remain valid in the original text (strings.ToLower can expand
// characters such as U+0130 into multiple code points).
func lowerASCII(s string) string {
	b := []byte(s)
	changed := false
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
			changed = true
		}
	}
	if !changed {
		return s
	}
	return string(b)
}

type wordingPair struct {
	from string
	to   string
}

func buildPairs(lib *WordingLibrary, groups []string) ([]wordingPair, []string, error) {
	if len(groups) == 0 {
		groups = []string{"all"}
	}
	want := map[string]bool{}
	all := false
	for _, g := range groups {
		g = strings.ToLower(strings.TrimSpace(g))
		if g == "all" {
			all = true
			continue
		}
		if g == "" {
			continue
		}
		if _, ok := lib.Groups[g]; !ok {
			return nil, nil, fmt.Errorf("unknown wording group %q", g)
		}
		want[g] = true
	}
	names := make([]string, 0, len(lib.Groups))
	for _, name := range lib.GroupOrder {
		if all || want[name] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil, fmt.Errorf("wording enabled no groups")
	}
	seen := map[string]bool{}
	var pairs []wordingPair
	for _, name := range names {
		for _, item := range lib.Groups[name].Items {
			from := strings.TrimSpace(item.Term)
			if from == "" || item.To == "" {
				continue
			}
			key := strings.ToLower(from)
			if seen[key] {
				continue
			}
			seen[key] = true
			pairs = append(pairs, wordingPair{from: from, to: item.To})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if len(pairs[i].from) != len(pairs[j].from) {
			return len(pairs[i].from) > len(pairs[j].from)
		}
		return pairs[i].from < pairs[j].from
	})
	return pairs, names, nil
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// boundaryOK rejects ASCII-word matches embedded inside larger ASCII words,
// so "crack" does not rewrite "cracking" as a substring.
func boundaryOK(text string, idx int, term string) bool {
	if len(term) == 0 || term[0] > 127 {
		return true
	}
	if idx > 0 && isASCIIWordByte(text[idx-1]) {
		return false
	}
	end := idx + len(term)
	if end < len(text) && isASCIIWordByte(text[end]) {
		return false
	}
	return true
}

func findWording(textLower, termLower, originalTerm string, pos int, originalText string) int {
	for from := pos; from <= len(textLower)-len(termLower); {
		i := strings.Index(textLower[from:], termLower)
		if i < 0 {
			return -1
		}
		abs := from + i
		if boundaryOK(originalText, abs, originalTerm) {
			return abs
		}
		from = abs + 1
	}
	return -1
}

// ApplyWording rewrites the configured terminology groups in one pass. Matches
// are chosen leftmost-first, longest-first; replacement output is never
// rescanned. It returns the rewritten text and the number of substitutions.
func ApplyWording(text string, groups []string) (string, int, error) {
	lib, err := LoadWordingLibrary()
	if err != nil {
		return text, 0, err
	}
	pairs, _, err := buildPairs(lib, groups)
	if err != nil {
		return text, 0, err
	}
	if len(pairs) == 0 || text == "" {
		return text, 0, nil
	}
	lower := lowerASCII(text)
	var out strings.Builder
	out.Grow(len(text) + 32)
	pos := 0
	changes := 0
	for pos < len(text) {
		bestIdx := -1
		var best *wordingPair
		for i := range pairs {
			p := &pairs[i]
			termLower := lowerASCII(p.from)
			idx := findWording(lower, termLower, p.from, pos, text)
			if idx < 0 {
				continue
			}
			if bestIdx < 0 || idx < bestIdx || (idx == bestIdx && len(p.from) > len(best.from)) {
				bestIdx = idx
				best = p
			}
		}
		if best == nil {
			out.WriteString(text[pos:])
			break
		}
		out.WriteString(text[pos:bestIdx])
		out.WriteString(best.to)
		changes++
		pos = bestIdx + len(best.from)
	}
	if changes == 0 {
		return text, 0, nil
	}
	return out.String(), changes, nil
}

// WordingGroups lists the loaded group names.
func WordingGroups() ([]string, error) {
	lib, err := LoadWordingLibrary()
	if err != nil {
		return nil, err
	}
	return append([]string(nil), lib.GroupOrder...), nil
}
