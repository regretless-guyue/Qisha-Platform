package pipeline

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Asset is one discovered entity in the recon asset ledger. The ledger is
// intentionally storage-agnostic; hosts can project it into the attack-surface
// graph or a database.
type Asset struct {
	Kind       string         `json:"kind"`
	Value      string         `json:"value"`
	Stage      string         `json:"stage,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
	FirstSeen  time.Time      `json:"first_seen"`
	LastSeen   time.Time      `json:"last_seen"`
	SeenCount  int            `json:"seen_count"`
}

// AssetLedger is a concurrency-safe deduplicating store for discovered assets.
// The identity key is kind + normalized value.
type AssetLedger struct {
	mu     sync.RWMutex
	assets map[string]Asset
	order  []string
	now    func() time.Time
}

func NewAssetLedger() *AssetLedger {
	return &AssetLedger{assets: make(map[string]Asset), now: func() time.Time { return time.Now().UTC() }}
}

func (l *AssetLedger) key(kind, value string) string {
	return strings.ToLower(strings.TrimSpace(kind)) + ":" + strings.TrimSpace(value)
}

// Add inserts or updates an asset and returns true when it was newly created.
func (l *AssetLedger) Add(asset Asset) bool {
	if l == nil {
		return false
	}
	asset.Kind = strings.ToLower(strings.TrimSpace(asset.Kind))
	asset.Value = strings.TrimSpace(asset.Value)
	if asset.Kind == "" {
		asset.Kind = "asset"
	}
	if asset.Value == "" {
		return false
	}
	key := l.key(asset.Kind, asset.Value)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.assets == nil {
		l.assets = make(map[string]Asset)
	}
	if l.now == nil {
		l.now = func() time.Time { return time.Now().UTC() }
	}
	now := l.now()
	if old, ok := l.assets[key]; ok {
		old.LastSeen = now
		old.SeenCount++
		if asset.Stage != "" {
			old.Stage = asset.Stage
		}
		if len(asset.Properties) > 0 {
			if old.Properties == nil {
				old.Properties = make(map[string]any)
			}
			for k, v := range asset.Properties {
				old.Properties[k] = v
			}
		}
		l.assets[key] = old
		return false
	}
	if asset.FirstSeen.IsZero() {
		asset.FirstSeen = now
	}
	asset.LastSeen = now
	asset.SeenCount = 1
	asset.Properties = copyMap(asset.Properties)
	l.assets[key] = asset
	l.order = append(l.order, key)
	return true
}

// IngestStage extracts assets from a stage output. The canonical output key is
// "assets"; it accepts []string and []any of strings, maps with kind/value, or
// nested []string values under "value".
func (l *AssetLedger) IngestStage(stage string, output map[string]any) int {
	if l == nil || len(output) == 0 {
		return 0
	}
	raw, ok := output["assets"]
	if !ok {
		return 0
	}
	count := 0
	ingest := func(kind, value string, props map[string]any) {
		if l.Add(Asset{Kind: kind, Value: value, Stage: stage, Properties: props}) {
			count++
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, value := range list {
			ingest(stage, value, nil)
		}
	case []any:
		for _, item := range list {
			switch v := item.(type) {
			case string:
				ingest(stage, v, nil)
			case map[string]any:
				kind, _ := v["kind"].(string)
				value, _ := v["value"].(string)
				props, _ := v["properties"].(map[string]any)
				if kind == "" {
					kind = stage
				}
				ingest(kind, value, props)
			}
		}
	case map[string]any:
		kind, _ := list["kind"].(string)
		value, _ := list["value"].(string)
		if kind == "" {
			kind = stage
		}
		ingest(kind, value, nil)
	}
	return count
}

func (l *AssetLedger) Snapshot() []Asset {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Asset, 0, len(l.order))
	for _, key := range l.order {
		asset := l.assets[key]
		asset.Properties = copyMap(asset.Properties)
		out = append(out, asset)
	}
	return out
}

// Len returns the number of unique assets.
func (l *AssetLedger) Len() int {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.assets)
}

// MergeEvidence renders the ledger as a deterministic summary string, useful
// for evidence/log lines without exposing full raw outputs.
func (l *AssetLedger) MergeEvidence() string {
	assets := l.Snapshot()
	sort.Slice(assets, func(i, j int) bool {
		if assets[i].Kind == assets[j].Kind {
			return assets[i].Value < assets[j].Value
		}
		return assets[i].Kind < assets[j].Kind
	})
	parts := make([]string, 0, len(assets))
	for _, a := range assets {
		parts = append(parts, fmt.Sprintf("%s=%s", a.Kind, a.Value))
	}
	return strings.Join(parts, ",")
}
