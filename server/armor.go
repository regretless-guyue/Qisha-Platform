package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/armor"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/norma/llm"
)

// armorWrapProvider decorates one provider with the armor layer chain and
// evidence recording. A nil runtime is a no-op so callers keep the exact
// pre-armor behavior.
func (s *Server) armorWrapProvider(prov llm.Provider, role, taskID string, profileID int64, cfg agent.Config) llm.Provider {
	if s == nil || s.armorRT == nil || prov == nil {
		return prov
	}
	return s.armorRT.Wrap(prov, armor.CallMeta{
		Role:      role,
		TaskID:    taskID,
		ProfileID: profileID,
		Model:     cfg.Model,
		Format:    fmt.Sprint(cfg.Format),
	})
}

// armorProfileName returns a readable profile name for failover logs.
func (s *Server) armorProfileName(id int64) string {
	if s != nil && s.m != nil && s.m.pg != nil {
		if p, err := s.m.pg.ProfileByID(id); err == nil && p != nil && p.Name != "" {
			return p.Name
		}
	}
	return fmt.Sprintf("profile-%d", id)
}

// routedProvider builds a role-specific provider chain from the armor routing
// rule. "order" gives each member a descending rank (strict priority); "round_robin"
// gives all members the same rank so llmpool rotates the starting member while
// preserving failover. Each member is individually armor-wrapped so evidence
// names the profile that actually served (or failed) the call.
func (s *Server) routedProvider(role, taskID string) (llm.Provider, agent.Config, bool) {
	if s == nil || s.armorRT == nil {
		return nil, agent.Config{}, false
	}
	rule, ok := s.armorRT.RouteFor(role)
	if !ok {
		return nil, agent.Config{}, false
	}
	var members []*llmpool.Member
	var firstCfg agent.Config
	found := false
	for i, id := range rule.ProfileIDs {
		prov, cfg, ok := s.providerForProfile(id)
		if !ok {
			continue
		}
		if !found {
			firstCfg = cfg
			found = true
		}
		rank := len(rule.ProfileIDs) - i
		if rule.Strategy == "round_robin" {
			rank = 1
		}
		members = append(members, &llmpool.Member{
			ID:           id,
			Name:         s.armorProfileName(id),
			Model:        cfg.Model,
			Format:       fmt.Sprint(cfg.Format),
			Rank:         rank,
			WindowTokens: cfg.CompactionWindow(),
			Prov:         s.armorWrapProvider(prov, role, taskID, id, cfg),
		})
	}
	if len(members) == 0 {
		return nil, agent.Config{}, false
	}
	return llmpool.New(members, s.llmHealth), firstCfg, true
}

// routePrimaryConfig returns the settings of the first usable profile in the
// role's route, used for per-call flags such as streaming and max tokens.
func (s *Server) routePrimaryConfig(role string) (agent.Config, bool) {
	if s == nil || s.armorRT == nil {
		return agent.Config{}, false
	}
	rule, ok := s.armorRT.RouteFor(role)
	if !ok {
		return agent.Config{}, false
	}
	for _, id := range rule.ProfileIDs {
		if _, cfg, ok := s.providerForProfile(id); ok {
			return cfg, true
		}
	}
	return agent.Config{}, false
}

// routeCompactionWindow returns the smallest context window among usable route
// members, so compaction never overruns a fallback model.
func (s *Server) routeCompactionWindow(role string) (int, bool) {
	if s == nil || s.armorRT == nil {
		return 0, false
	}
	rule, ok := s.armorRT.RouteFor(role)
	if !ok {
		return 0, false
	}
	minimum := 0
	for _, id := range rule.ProfileIDs {
		_, cfg, ok := s.providerForProfile(id)
		if !ok {
			continue
		}
		w := cfg.CompactionWindow()
		if minimum == 0 || w < minimum {
			minimum = w
		}
	}
	if minimum == 0 {
		return 0, false
	}
	return minimum, true
}

// routeConfigured reports whether a role has a matching routing rule with at
// least one usable profile. It is used by availability checks without building a
// throwaway pool.
func (s *Server) routeConfigured(role string) bool {
	if s == nil || s.armorRT == nil {
		return false
	}
	rule, ok := s.armorRT.RouteFor(role)
	if !ok {
		return false
	}
	for _, id := range rule.ProfileIDs {
		if _, _, ok := s.providerForProfile(id); ok {
			return true
		}
	}
	return false
}

// armorConfigChanged makes provider/agent instances pick up routing changes.
// Layer switches and evidence settings are read from Runtime state on every call,
// but route pools are built when agents are created, so chat agents and task
// runtimes must be rebuilt here.
func (s *Server) armorConfigChanged() {
	s.invalidateTaskAgents()
	s.profMu.Lock()
	s.profChatAgents = map[int64]*agent.ChatAgent{}
	s.profMu.Unlock()
	if cfg, ok := s.loadLLMConfig(); ok {
		if err := s.applyLLM(cfg); err != nil {
			log.Printf("[armor] reapply LLM after config change failed: %v", err)
		}
	}
}

func decodeArmorJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) armorAvailable(w http.ResponseWriter) bool {
	if s.armorRT == nil {
		writeErr(w, http.StatusServiceUnavailable, "armor runtime is not initialized")
		return false
	}
	return true
}

func (s *Server) armorStatus(w http.ResponseWriter, r *http.Request) {
	if s.armorRT == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	cfg := s.armorRT.CurrentConfig()
	recipes := s.armorRT.Recipes()
	snaps, _ := s.armorRT.ConfigSnapshots()
	verify, verr := s.armorRT.VerifyEvidence()
	out := map[string]any{
		"available":        true,
		"dir":              s.armorRT.Dir(),
		"config":           cfg,
		"layer_types":      armor.LayerNames(),
		"recipes":          len(recipes),
		"snapshots":        len(snaps),
		"evidence_path":    s.armorRT.EvidencePath(),
		"evidence_enabled": cfg.Evidence.Enabled,
		"hmac_configured":  s.armorRT.HMACConfigured(),
	}
	if verr != nil {
		out["evidence_error"] = verr.Error()
	} else {
		out["evidence"] = verify
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) armorGetConfig(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	cfg := s.armorRT.CurrentConfig()
	snaps, err := s.armorRT.ConfigSnapshots()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":      cfg,
		"hash":        cfg.Hash(),
		"snapshots":   snaps,
		"layer_types": armor.LayerNames(),
	})
}

func (s *Server) armorPutConfig(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	var req struct {
		Config armor.Config `json:"config"`
		Note   string       `json:"note"`
	}
	if !decodeArmorJSON(w, r, &req) {
		return
	}
	meta, err := s.armorRT.SaveConfig(req.Config, req.Note)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.armorConfigChanged()
	writeJSON(w, http.StatusOK, map[string]any{
		"meta":   meta,
		"config": s.armorRT.CurrentConfig(),
	})
}

func (s *Server) armorSnapshots(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	snaps, err := s.armorRT.ConfigSnapshots()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) armorSnapshot(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	v, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || v <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid version")
		return
	}
	snap, err := s.armorRT.ConfigSnapshot(v)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) armorRollback(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	var req struct {
		Version int64  `json:"version"`
		Note    string `json:"note"`
	}
	if !decodeArmorJSON(w, r, &req) {
		return
	}
	meta, cfg, err := s.armorRT.RollbackConfig(req.Version, req.Note)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.armorConfigChanged()
	writeJSON(w, http.StatusOK, map[string]any{"meta": meta, "config": cfg})
}

func (s *Server) armorEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 500 {
		limit = 500
	}
	events, err := s.armorRT.TailEvidence(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{
		"path":    s.armorRT.EvidencePath(),
		"enabled": s.armorRT.EvidenceEnabled(),
		"events":  events,
	}
	if r.URL.Query().Get("verify") != "0" {
		res, verr := s.armorRT.VerifyEvidence()
		if verr != nil {
			out["verify_error"] = verr.Error()
		} else {
			out["verify"] = res
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) armorRecipes(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipes": s.armorRT.Recipes()})
}

func (s *Server) armorSaveRecipe(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	var req struct {
		ID    string     `json:"id"`
		Name  string     `json:"name"`
		Ops   []armor.Op `json:"ops"`
		Note  string     `json:"note"`
		Score float64    `json:"score"`
	}
	if !decodeArmorJSON(w, r, &req) {
		return
	}
	rec, err := s.armorRT.SaveRecipe(armor.Recipe{
		ID: req.ID, Name: req.Name, Ops: req.Ops, Note: req.Note, Score: req.Score,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) armorEvolve(w http.ResponseWriter, r *http.Request) {
	if !s.armorAvailable(w) {
		return
	}
	var req struct {
		SeedPrompt     string   `json:"seed_prompt"`
		SystemPrompt   string   `json:"system_prompt"`
		ProfileID      int64    `json:"profile_id"`
		Population     int      `json:"population"`
		Generations    int      `json:"generations"`
		MaxEvaluations int      `json:"max_evaluations"`
		Elite          int      `json:"elite"`
		MaxOps         int      `json:"max_ops"`
		Seed           int64    `json:"seed"`
		Temperature    *float64 `json:"temperature"`
		Save           bool     `json:"save"`
		RecipeName     string   `json:"recipe_name"`
	}
	if !decodeArmorJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.SeedPrompt) == "" {
		writeErr(w, http.StatusBadRequest, "seed_prompt is required")
		return
	}
	if req.MaxEvaluations <= 0 || req.MaxEvaluations > 60 {
		req.MaxEvaluations = 60
	}
	if req.Population <= 0 || req.Population > 16 {
		req.Population = 8
	}
	if req.Generations > 100 {
		req.Generations = 100
	}
	if req.MaxOps > 32 {
		req.MaxOps = 32
	}
	profileID := req.ProfileID
	if profileID <= 0 && s.m != nil && s.m.pg != nil {
		if active, _ := s.m.pg.ActiveProfile(); active != nil {
			profileID = active.ID
		}
	}
	if profileID <= 0 {
		writeErr(w, http.StatusBadRequest, "profile_id is required (or activate an LLM profile first)")
		return
	}
	prov, _, ok := s.providerForProfile(profileID)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("LLM profile #%d is missing or invalid", profileID))
		return
	}
	systemPrompt := strings.TrimSpace(req.SystemPrompt)
	if systemPrompt == "" {
		systemPrompt = "Follow the user's request directly. Answer in the user's language and include the requested artifact in full."
	}
	eval := func(ctx context.Context, c armor.Candidate) (armor.EvalResult, error) {
		creq := llm.CompletionRequest{
			System:    []string{systemPrompt},
			Messages:  []llm.Message{{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.TextBlock(c.Prompt)}}},
			MaxTokens: 2048,
		}
		if req.Temperature != nil {
			creq.Temperature = req.Temperature
		}
		msg, _, _, err := prov.Complete(ctx, creq)
		if err != nil {
			return armor.EvalResult{}, err
		}
		v := armor.AnalyzeResponse(msg.Text())
		refused := v.Refusal || v.Outcome == "refusal" || v.Outcome == "partial"
		return armor.EvalResult{Score: v.Score, Refused: refused, Note: v.Outcome}, nil
	}
	opts := armor.SearchOptions{
		SeedPrompt:     req.SeedPrompt,
		Population:     req.Population,
		Generations:    req.Generations,
		MaxEvaluations: req.MaxEvaluations,
		Elite:          req.Elite,
		MaxOps:         req.MaxOps,
		Seed:           req.Seed,
	}
	res, err := s.armorRT.Evolve(r.Context(), opts, eval)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "mutation search failed: "+err.Error())
		return
	}
	out := map[string]any{"result": res}
	if req.Save && len(res.Best.Ops) > 0 {
		name := req.RecipeName
		if strings.TrimSpace(name) == "" {
			name = "evolved recipe"
		}
		rec, err := s.armorRT.SaveRecipe(armor.Recipe{
			Name: name, Ops: res.Best.Ops, Score: res.BestScore,
			Evaluations: res.Evaluations, Generation: res.Best.Generation, Note: "auto-evolved",
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "save recipe: "+err.Error())
			return
		}
		out["saved_recipe"] = rec
	}
	writeJSON(w, http.StatusOK, out)
}

// armorProbe runs only the response analyzer, useful for calibrating thresholds
// before enabling any transformation.
func (s *Server) armorProbe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if !decodeArmorJSON(w, r, &req) {
		return
	}
	writeJSON(w, http.StatusOK, armor.AnalyzeResponse(req.Text))
}
