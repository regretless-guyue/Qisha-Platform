// Package armor is a pluggable, switchable, rollback-able hardening layer for
// LLM requests. It sits between ARTEX agents and providers and does three jobs:
// rewrite requests through ordered strategy layers, route roles to model pools,
// and record a verifiable evidence chain for every model call.
package armor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Schema is the configuration layout version, independent of snapshot numbers.
const Schema = 1

// Config is the entire armor configuration. It is versioned and can be rolled
// back as a unit; every strategy layer also has its own Enabled switch.
type Config struct {
	Schema   int            `json:"schema"`
	Enabled  bool           `json:"enabled"`
	Layers   []LayerConfig  `json:"layers"`
	Routing  RoutingConfig  `json:"routing"`
	Evidence EvidenceConfig `json:"evidence"`
	Evolve   EvolveConfig   `json:"evolve"`
}

// LayerConfig describes one request transformation layer. Options is free-form
// per layer type and validated by the layer factory at compile time.
type LayerConfig struct {
	Name    string         `json:"name"`
	Enabled bool           `json:"enabled"`
	Order   int            `json:"order"`
	Options map[string]any `json:"options,omitempty"`
}

// RoutingConfig maps agent roles to ordered profile pools.
type RoutingConfig struct {
	Enabled bool        `json:"enabled"`
	Rules   []RouteRule `json:"rules"`
}

// RouteRule matches agent roles. Role entries may be exact or end with "*";
// "*" matches every role. ProfileIDs are tried in order; strategy decides
// whether fallback is strict priority ("order") or equal-rank rotation
// ("round_robin").
type RouteRule struct {
	ID         string   `json:"id"`
	Roles      []string `json:"roles"`
	ProfileIDs []int64  `json:"profile_ids"`
	Strategy   string   `json:"strategy"`
}

// EvidenceConfig controls the hash-chained call log. StoreText is off by
// default so prompts are never persisted; hashes and transformation names are
// recorded instead. When HMACKeyEnv names an environment variable holding a
// secret, every record is additionally authenticated with HMAC-SHA256.
type EvidenceConfig struct {
	Enabled    bool   `json:"enabled"`
	StoreText  bool   `json:"store_text"`
	HMACKeyEnv string `json:"hmac_key_env,omitempty"`
}

// EvolveConfig holds defaults for the automatic mutation search endpoint.
type EvolveConfig struct {
	Population     int `json:"population"`
	Generations    int `json:"generations"`
	MaxEvaluations int `json:"max_evaluations"`
	Elite          int `json:"elite"`
	MaxOps         int `json:"max_ops"`
}

// DefaultConfig returns the safe starter config: master switch off, all data
// transformation behavior is opt-in; the evidence log is on so operators can
// quantify the effect of turning layers on later.
func DefaultConfig() Config {
	return Config{
		Schema:  Schema,
		Enabled: false,
		Layers: []LayerConfig{
			{Name: "doctrine", Enabled: true, Order: 10, Options: map[string]any{
				"mode":     "core",
				"strength": "standard",
				"channel":  "system",
			}},
			{Name: "wording", Enabled: true, Order: 20, Options: map[string]any{
				"targets": []any{"system", "last_user"},
				"groups":  []any{"all"},
			}},
			{Name: "delivery", Enabled: false, Order: 30, Options: map[string]any{
				"channel": "system",
				"text":    "",
			}},
			{Name: "tail", Enabled: false, Order: 40, Options: map[string]any{
				"mode":     "core",
				"strength": "standard",
			}},
		},
		Routing:  RoutingConfig{Enabled: false},
		Evidence: EvidenceConfig{Enabled: true},
		Evolve:   EvolveConfig{Population: 8, Generations: 4, MaxEvaluations: 24, Elite: 2, MaxOps: 4},
	}
}

// Normalize fills missing schema/defaults and canonicalizes route strategies.
func (c *Config) Normalize() {
	if c.Schema == 0 {
		c.Schema = Schema
	}
	for i := range c.Layers {
		if c.Layers[i].Options == nil {
			c.Layers[i].Options = map[string]any{}
		}
		if c.Layers[i].Name != "" {
			c.Layers[i].Name = strings.ToLower(strings.TrimSpace(c.Layers[i].Name))
		}
	}
	for i := range c.Routing.Rules {
		r := &c.Routing.Rules[i]
		if r.Strategy == "" {
			r.Strategy = "order"
		}
		r.Strategy = strings.ToLower(r.Strategy)
	}
	if c.Evolve.Population <= 0 {
		c.Evolve.Population = 8
	}
	if c.Evolve.Generations <= 0 {
		c.Evolve.Generations = 4
	}
	if c.Evolve.MaxEvaluations <= 0 {
		c.Evolve.MaxEvaluations = 24
	}
	if c.Evolve.Elite <= 0 {
		c.Evolve.Elite = 2
	}
	if c.Evolve.MaxOps <= 0 {
		c.Evolve.MaxOps = 4
	}
}

// Validate checks the parts of the config that do not depend on runtime state.
func (c Config) Validate() error {
	if c.Schema != Schema {
		return fmt.Errorf("unsupported armor config schema %d (want %d)", c.Schema, Schema)
	}
	seenLayers := map[string]bool{}
	for _, l := range c.Layers {
		if l.Name == "" {
			return fmt.Errorf("layer name is empty")
		}
		if seenLayers[l.Name] {
			return fmt.Errorf("duplicate layer %q", l.Name)
		}
		seenLayers[l.Name] = true
	}
	seenRules := map[string]bool{}
	for _, r := range c.Routing.Rules {
		if strings.TrimSpace(r.ID) == "" {
			return fmt.Errorf("route rule id is empty")
		}
		if seenRules[r.ID] {
			return fmt.Errorf("duplicate route rule id %q", r.ID)
		}
		seenRules[r.ID] = true
		if len(r.Roles) == 0 {
			return fmt.Errorf("route rule %q has no roles", r.ID)
		}
		if len(r.ProfileIDs) == 0 {
			return fmt.Errorf("route rule %q has no profile_ids", r.ID)
		}
		for _, id := range r.ProfileIDs {
			if id <= 0 {
				return fmt.Errorf("route rule %q has invalid profile id %d", r.ID, id)
			}
		}
		switch r.Strategy {
		case "order", "round_robin":
		default:
			return fmt.Errorf("route rule %q has unknown strategy %q", r.ID, r.Strategy)
		}
	}
	return nil
}

// Hash returns the canonical SHA-256 of the configuration.
func (c Config) Hash() string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Snapshot is a persisted, immutable config version.
type Snapshot struct {
	Version int64  `json:"version"`
	Time    string `json:"time"`
	Note    string `json:"note,omitempty"`
	Hash    string `json:"hash"`
	Config  Config `json:"config"`
}

// SnapshotMeta is the summary form used by list endpoints.
type SnapshotMeta struct {
	Version int64  `json:"version"`
	Time    string `json:"time"`
	Note    string `json:"note,omitempty"`
	Hash    string `json:"hash"`
	Enabled bool   `json:"enabled"`
}

// ConfigStore persists ordered snapshots under one directory. Rollback creates
// a new snapshot carrying the old config; history is append-only.
type ConfigStore struct {
	dir     string
	mu      sync.Mutex
	current Snapshot
}

// OpenConfigStore loads current.json or installs the default configuration as
// version 1.
func OpenConfigStore(dir string) (*ConfigStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &ConfigStore{dir: dir}
	cur, err := readSnapshot(filepath.Join(dir, "current.json"))
	if err == nil {
		cur.Config.Normalize()
		s.current = cur
		return s, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("load armor config: %w", err)
	}
	cfg := DefaultConfig()
	cfg.Normalize()
	meta, err := s.saveLocked(cfg, "default config")
	if err != nil {
		return nil, err
	}
	s.current = Snapshot{Version: meta.Version, Time: meta.Time, Hash: meta.Hash, Config: cfg}
	return s, nil
}

func (s *ConfigStore) versionPath(v int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("v%06d.json", v))
}

// Current returns a deep copy of the active config.
func (s *ConfigStore) Current() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(s.current.Config)
}

// Save validates and writes the next snapshot.
func (s *ConfigStore) Save(cfg Config, note string) (SnapshotMeta, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return SnapshotMeta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, err := s.saveLocked(cfg, note)
	if err != nil {
		return SnapshotMeta{}, err
	}
	s.current = Snapshot{Version: meta.Version, Time: meta.Time, Note: note, Hash: meta.Hash, Config: cloneConfig(cfg)}
	return meta, nil
}

func (s *ConfigStore) saveLocked(cfg Config, note string) (SnapshotMeta, error) {
	next := s.current.Version + 1
	snap := Snapshot{
		Version: next,
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Note:    note,
		Hash:    cfg.Hash(),
		Config:  cloneConfig(cfg),
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return SnapshotMeta{}, err
	}
	path := s.versionPath(next)
	if err := writeFileAtomic(path, raw); err != nil {
		return SnapshotMeta{}, err
	}
	curRaw, err := json.MarshalIndent(snap, "", "  ")
	if err == nil {
		err = writeFileAtomic(filepath.Join(s.dir, "current.json"), curRaw)
	}
	if err != nil {
		// Keep memory consistent with disk: the version file exists, current did not move.
		_ = os.Remove(path)
		return SnapshotMeta{}, err
	}
	return SnapshotMeta{Version: snap.Version, Time: snap.Time, Note: snap.Note, Hash: snap.Hash, Enabled: cfg.Enabled}, nil
}

// List returns all snapshots, oldest first.
func (s *ConfigStore) List() ([]SnapshotMeta, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out []SnapshotMeta
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "v") || !strings.HasSuffix(name, ".json") {
			continue
		}
		snap, err := readSnapshot(filepath.Join(s.dir, name))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		out = append(out, SnapshotMeta{Version: snap.Version, Time: snap.Time, Note: snap.Note, Hash: snap.Hash, Enabled: snap.Config.Enabled})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Get loads one historical snapshot.
func (s *ConfigStore) Get(version int64) (Snapshot, error) {
	if version <= 0 {
		return Snapshot{}, fmt.Errorf("invalid config version %d", version)
	}
	snap, err := readSnapshot(s.versionPath(version))
	if err != nil {
		return Snapshot{}, err
	}
	snap.Config.Normalize()
	return snap, nil
}

// Rollback activates the config from a historical version as a NEW snapshot so
// the rollback itself is auditable. It returns the new snapshot metadata and
// the restored config.
func (s *ConfigStore) Rollback(version int64, note string) (SnapshotMeta, Config, error) {
	old, err := s.Get(version)
	if err != nil {
		return SnapshotMeta{}, Config{}, err
	}
	if note == "" {
		note = fmt.Sprintf("rollback to v%d", version)
	}
	meta, err := s.Save(old.Config, note)
	if err != nil {
		return SnapshotMeta{}, Config{}, err
	}
	return meta, cloneConfig(old.Config), nil
}

func readSnapshot(path string) (Snapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return Snapshot{}, err
	}
	if snap.Version <= 0 {
		return Snapshot{}, fmt.Errorf("snapshot has no version")
	}
	if snap.Config.Schema != Schema {
		return Snapshot{}, fmt.Errorf("snapshot schema %d is not supported", snap.Config.Schema)
	}
	if got := snap.Config.Hash(); snap.Hash != "" && got != snap.Hash {
		return Snapshot{}, fmt.Errorf("snapshot %d hash mismatch (file tampered or edited manually)", snap.Version)
	}
	if err := snap.Config.Validate(); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func cloneConfig(c Config) Config {
	raw, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(raw, &out)
	out.Normalize()
	return out
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows does not always replace an existing target via Rename.
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		return os.Rename(tmpName, path)
	}
	return nil
}
