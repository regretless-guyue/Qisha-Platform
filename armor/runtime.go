package armor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Autumn-27/norma/llm"
)

// compiledLayer is one layer instance plus its config position.
type compiledLayer struct {
	cfg LayerConfig
	imp Layer
}

// runtimeState is an immutable snapshot replaced atomically on every config
// change, so request handling never takes the save lock.
type runtimeState struct {
	cfg    Config
	layers []compiledLayer
}

// Runtime owns armor config, layers, recipe store and evidence log for one
// ARTEX data directory. All files live under <dataDir>/armor.
type Runtime struct {
	dir      string
	cfgStore *ConfigStore
	recipes  *RecipeStore
	evidence *EvidenceLog
	key      []byte

	mu    sync.RWMutex
	state runtimeState
}

// Open initializes the armor runtime under dataDir/armor. It creates the default
// config on first run and verifies an existing evidence chain before opening it
// for append.
func Open(dataDir string) (*Runtime, error) {
	root := filepath.Join(dataDir, "armor")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	cfgStore, err := OpenConfigStore(filepath.Join(root, "config"))
	if err != nil {
		return nil, err
	}
	cfg := cfgStore.Current()
	key := evidenceKey(cfg)
	ev, err := OpenEvidenceLog(filepath.Join(root, "evidence.jsonl"), key)
	if err != nil {
		return nil, err
	}
	recipes, err := OpenRecipeStore(filepath.Join(root, "recipes.json"))
	if err != nil {
		_ = ev.Close()
		return nil, err
	}
	rt := &Runtime{dir: root, cfgStore: cfgStore, recipes: recipes, evidence: ev, key: key}
	layers, err := rt.compile(cfg)
	if err != nil {
		_ = ev.Close()
		return nil, err
	}
	rt.state = runtimeState{cfg: cfg, layers: layers}
	return rt, nil
}

func evidenceKey(cfg Config) []byte {
	name := strings.TrimSpace(cfg.Evidence.HMACKeyEnv)
	if name == "" {
		return nil
	}
	v := os.Getenv(name)
	if v == "" {
		return nil
	}
	return []byte(v)
}

// Close releases the evidence log.
func (rt *Runtime) Close() error {
	if rt == nil || rt.evidence == nil {
		return nil
	}
	return rt.evidence.Close()
}

// Dir returns the armor data directory.
func (rt *Runtime) Dir() string { return rt.dir }

// Active reports whether calls need wrapping at all (transform or evidence on).
func (rt *Runtime) Active() bool {
	if rt == nil {
		return false
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.state.cfg.Enabled || rt.state.cfg.Evidence.Enabled
}

func (rt *Runtime) storeText() bool {
	if rt == nil {
		return false
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.state.cfg.Evidence.Enabled && rt.state.cfg.Evidence.StoreText
}

// CurrentConfig returns a deep copy of the active configuration.
func (rt *Runtime) CurrentConfig() Config {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return cloneConfig(rt.state.cfg)
}

func (rt *Runtime) compile(cfg Config) ([]compiledLayer, error) {
	lcfg := append([]LayerConfig(nil), cfg.Layers...)
	sort.SliceStable(lcfg, func(i, j int) bool { return lcfg[i].Order < lcfg[j].Order })
	out := make([]compiledLayer, 0, len(lcfg))
	for _, lc := range lcfg {
		if !lc.Enabled {
			continue
		}
		f, ok := layerFactories[strings.ToLower(lc.Name)]
		if !ok {
			return nil, fmt.Errorf("armor layer %q is not registered (known: %s)", lc.Name, strings.Join(LayerNames(), ", "))
		}
		imp, err := f(rt, lc)
		if err != nil {
			return nil, fmt.Errorf("armor layer %q: %w", lc.Name, err)
		}
		out = append(out, compiledLayer{cfg: lc, imp: imp})
	}
	return out, nil
}

// SaveConfig validates, compiles, and persists a new config snapshot.
func (rt *Runtime) SaveConfig(cfg Config, note string) (SnapshotMeta, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return SnapshotMeta{}, err
	}
	layers, err := rt.compile(cfg)
	if err != nil {
		return SnapshotMeta{}, err
	}
	meta, err := rt.cfgStore.Save(cfg, note)
	if err != nil {
		return SnapshotMeta{}, err
	}
	rt.mu.Lock()
	rt.state = runtimeState{cfg: cloneConfig(cfg), layers: layers}
	rt.mu.Unlock()
	return meta, nil
}

// ConfigSnapshots lists all historical config versions, oldest first.
func (rt *Runtime) ConfigSnapshots() ([]SnapshotMeta, error) { return rt.cfgStore.List() }

// ConfigSnapshot loads one historical version.
func (rt *Runtime) ConfigSnapshot(version int64) (Snapshot, error) { return rt.cfgStore.Get(version) }

// RollbackConfig activates a historical version as a new snapshot.
func (rt *Runtime) RollbackConfig(version int64, note string) (SnapshotMeta, Config, error) {
	old, err := rt.cfgStore.Get(version)
	if err != nil {
		return SnapshotMeta{}, Config{}, err
	}
	if note == "" {
		note = fmt.Sprintf("rollback to v%d", version)
	}
	meta, err := rt.SaveConfig(old.Config, note)
	if err != nil {
		return SnapshotMeta{}, Config{}, err
	}
	return meta, cloneConfig(old.Config), nil
}

// Transform applies every enabled layer in ascending Order to req. It returns
// a description for every layer that ran (including no-ops and errors) so the
// evidence record shows the full decision trail.
func (rt *Runtime) Transform(meta CallMeta, req *llm.CompletionRequest) []Transformation {
	if rt == nil || req == nil {
		return nil
	}
	rt.mu.RLock()
	st := rt.state
	rt.mu.RUnlock()
	if !st.cfg.Enabled {
		return nil
	}
	var out []Transformation
	original := cloneRequest(*req)
	for _, cl := range st.layers {
		env := &LayerEnv{Request: req, Meta: meta, Config: st.cfg, RT: rt}
		n, detail, err := cl.imp.Apply(env)
		tr := Transformation{Layer: cl.cfg.Name, Detail: detail, Changes: n}
		switch {
		case err != nil:
			// Fail safe: send the untouched request rather than a half-transformed
			// one, and record why the chain stopped. A broken recipe reference is a
			// configuration problem, not a reason to alter the user's prompt partially.
			*req = original
			tr.Status = "error: " + err.Error()
			out = append(out, tr)
			return out
		case n > 0:
			tr.Status = "applied"
		default:
			tr.Status = "noop"
		}
		out = append(out, tr)
	}
	return out
}

// RouteFor returns the first enabled routing rule whose role patterns match.
// Matching supports exact roles, a trailing "*" prefix, and the catch-all "*".
func (rt *Runtime) RouteFor(role string) (RouteRule, bool) {
	if rt == nil {
		return RouteRule{}, false
	}
	rt.mu.RLock()
	cfg := rt.state.cfg
	rt.mu.RUnlock()
	if !cfg.Routing.Enabled {
		return RouteRule{}, false
	}
	role = strings.TrimSpace(role)
	for _, rule := range cfg.Routing.Rules {
		for _, pat := range rule.Roles {
			pat = strings.TrimSpace(pat)
			if pat == "*" || pat == role {
				return cloneRule(rule), true
			}
			if strings.HasSuffix(pat, "*") && strings.HasPrefix(role, strings.TrimSuffix(pat, "*")) {
				return cloneRule(rule), true
			}
		}
	}
	return RouteRule{}, false
}

func cloneRule(r RouteRule) RouteRule {
	out := r
	out.Roles = append([]string(nil), r.Roles...)
	out.ProfileIDs = append([]int64(nil), r.ProfileIDs...)
	return out
}

// Recipes lists the persisted mutation recipes ordered by score.
func (rt *Runtime) Recipes() []Recipe {
	if rt == nil || rt.recipes == nil {
		return nil
	}
	return rt.recipes.List()
}

// Recipe returns one stored mutation recipe.
func (rt *Runtime) Recipe(id string) (Recipe, bool) {
	if rt == nil || rt.recipes == nil {
		return Recipe{}, false
	}
	return rt.recipes.Get(id)
}

// SaveRecipe persists a mutation recipe.
func (rt *Runtime) SaveRecipe(r Recipe) (Recipe, error) {
	if rt == nil || rt.recipes == nil {
		return Recipe{}, fmt.Errorf("armor runtime is not initialized")
	}
	return rt.recipes.Save(r)
}

// Evolve runs a mutation search bounded by cfg.Evolve unless opts overrides.
func (rt *Runtime) Evolve(ctx context.Context, opts SearchOptions, eval Evaluator) (SearchResult, error) {
	cfg := rt.CurrentConfig()
	if opts.Population <= 0 {
		opts.Population = cfg.Evolve.Population
	}
	if opts.Generations <= 0 {
		opts.Generations = cfg.Evolve.Generations
	}
	if opts.MaxEvaluations <= 0 {
		opts.MaxEvaluations = cfg.Evolve.MaxEvaluations
	}
	if opts.Elite <= 0 {
		opts.Elite = cfg.Evolve.Elite
	}
	if opts.MaxOps <= 0 {
		opts.MaxOps = cfg.Evolve.MaxOps
	}
	return Search(ctx, opts, eval)
}

// EvidencePath returns the evidence JSONL path.
func (rt *Runtime) EvidencePath() string {
	if rt == nil || rt.evidence == nil {
		return ""
	}
	return rt.evidence.Path()
}

// EvidenceEnabled reports whether evidence recording is switched on.
func (rt *Runtime) EvidenceEnabled() bool {
	if rt == nil {
		return false
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.state.cfg.Evidence.Enabled
}

// VerifyEvidence checks the full chain and, when configured, HMAC signatures.
func (rt *Runtime) VerifyEvidence() (VerifyResult, error) {
	if rt == nil || rt.evidence == nil {
		return VerifyResult{}, fmt.Errorf("armor runtime is not initialized")
	}
	return rt.evidence.Verify(rt.key)
}

// TailEvidence returns the last n events.
func (rt *Runtime) TailEvidence(n int) ([]EvidenceEvent, error) {
	if rt == nil || rt.evidence == nil {
		return nil, fmt.Errorf("armor runtime is not initialized")
	}
	return rt.evidence.Tail(n)
}

// HMACConfigured reports whether an HMAC key was loaded at startup.
func (rt *Runtime) HMACConfigured() bool { return len(rt.key) > 0 }
