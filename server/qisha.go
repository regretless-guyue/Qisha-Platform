package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/core/c2"
	"github.com/Autumn-27/artex/core/execution"
	sessionstate "github.com/Autumn-27/artex/core/session_state"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/modules/c2/c2mcp"
	"github.com/Autumn-27/artex/modules/defense"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
	"github.com/Autumn-27/artex/modules/lateral"
	"github.com/Autumn-27/artex/modules/recon/graph"
)

// qishaRuntime wires the productised Qisha services to one shared execution
// gateway, so MCP tools, C2 tasks and evidence all pass through the same
// policy and hash chain.
type qishaRuntime struct {
	tools        *mcpbridge.Registry
	bridge       *mcpbridge.Bridge
	c2           *c2.Registry
	dispatcher   *c2.Dispatcher
	gateway      *execution.Gateway
	recorder     execution.Recorder
	monitor      *defense.Monitor
	session      *sessionstate.Store
	toolsPath    string
	policy       execution.ScopePolicyConfig
	evidencePath string
	fileEvidence bool
	knowledge    *knowledgeStore
}

// qishaExecutor routes c2.task to the C2 registry and every other request to
// the existing ARTEX sandbox. The sandbox manager is resolved at call time so
// late sandbox initialisation is picked up, and a missing manager fails closed.
type qishaExecutor struct {
	c2      *c2.Registry
	workDir string
}

func (e *qishaExecutor) Execute(ctx context.Context, req execution.Request) (execution.Result, error) {
	if req.Tool == "c2.task" || req.Tool == "c2.listener" || req.Tool == "c2.payload" {
		return (&c2.GatewayExecutor{Registry: e.c2}).Execute(ctx, req)
	}
	if req.Tool == nativeExecutable {
		return nativeExecutor{}.Execute(ctx, req)
	}
	mgr := sandbox.Default()
	if mgr == nil {
		return execution.Result{}, errors.New("qisha sandbox is not initialized")
	}
	// Docker mode stays fail-closed: a misconfigured Docker daemon must never
	// silently downgrade to host execution. Local mode (the default for a
	// standalone Windows/Linux install) uses direct argv exec without a shell.
	if mgr.Enabled() {
		ex := &execution.SandboxExecutor{Manager: mgr, Scope: sandbox.ScopeTask}
		return ex.Execute(ctx, req)
	}
	if mgr.Config().Mode == sandbox.ModeDocker {
		return execution.Result{}, errors.New("qisha sandbox: docker mode is configured but unavailable")
	}
	ex := &execution.LocalExecutor{WorkDir: e.workDir, DefaultTimeout: 2 * time.Minute, MaxOutput: 2 << 20}
	return ex.Execute(ctx, req)
}

func newQishaRuntime(dataDir string) (*qishaRuntime, error) {
	tools, toolsPath, err := loadQishaTools(dataDir)
	if err != nil {
		return nil, err
	}
	if err := c2mcp.Register(tools); err != nil {
		return nil, fmt.Errorf("qisha c2 tools: %w", err)
	}
	allowed := make([]string, 0, len(tools.Tools())+1)
	seen := map[string]bool{}
	for _, tool := range tools.Tools() {
		exe := strings.TrimSpace(tool.Command.Executable)
		if exe != "" && !seen[exe] {
			seen[exe] = true
			allowed = append(allowed, exe)
		}
	}
	for _, name := range []string{"c2.task", "c2.listener", "c2.payload"} {
		if !seen[name] {
			seen[name] = true
			allowed = append(allowed, name)
		}
	}

	policyCfg := execution.ScopePolicyConfig{
		AllowedTools:      allowed,
		MaxRisk:           execution.RiskCritical,
		RequireApprovalAt: execution.RiskNone,
	}
	if dataDir != "" {
		policyPath := filepath.Join(dataDir, "qisha-policy.json")
		raw, err := os.ReadFile(policyPath)
		if err == nil {
			var ov execution.ScopePolicyConfig
			if err := json.Unmarshal(raw, &ov); err != nil {
				return nil, fmt.Errorf("qisha policy: %w", err)
			}
			if len(ov.AllowedTools) > 0 {
				policyCfg.AllowedTools = append([]string(nil), ov.AllowedTools...)
			}
			if len(ov.DeniedTools) > 0 {
				policyCfg.DeniedTools = append([]string(nil), ov.DeniedTools...)
			}
			if len(ov.AllowedTargets) > 0 {
				policyCfg.AllowedTargets = append([]string(nil), ov.AllowedTargets...)
			}
			if len(ov.DeniedTargets) > 0 {
				policyCfg.DeniedTargets = append([]string(nil), ov.DeniedTargets...)
			}
			if ov.MaxRisk != "" {
				policyCfg.MaxRisk = ov.MaxRisk
			}
			// Qisha runs in direct-execution mode: an old policy file can narrow
			// tools/targets/risk, but it cannot reintroduce manual approval gates.
			policyCfg.RequireApprovalAt = execution.RiskNone
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("qisha policy: %w", err)
		}
	}
	policyAllowed := map[string]bool{}
	for _, name := range policyCfg.AllowedTools {
		policyAllowed[name] = true
	}
	for _, name := range []string{"c2.task", "c2.listener", "c2.payload"} {
		if !policyAllowed[name] {
			policyCfg.AllowedTools = append(policyCfg.AllowedTools, name)
		}
	}

	policy, err := execution.NewScopePolicy(policyCfg)
	if err != nil {
		return nil, err
	}

	var recorder execution.Recorder = execution.NewMemoryRecorder()
	evidencePath := "memory"
	fileEvidence := false
	if dataDir != "" {
		fr, ferr := execution.NewFileRecorder(filepath.Join(dataDir, "qisha-evidence.jsonl"))
		if ferr != nil {
			log.Printf("[qisha] evidence file unavailable, using in-memory recorder: %v", ferr)
		} else {
			recorder = fr
			evidencePath = fr.Path()
			fileEvidence = true
		}
	}

	c2Reg := c2.NewRegistry()
	gateway, err := execution.NewGateway(policy, &qishaExecutor{c2: c2Reg, workDir: dataDir}, recorder)
	if err != nil {
		return nil, err
	}
	bridge, err := mcpbridge.NewBridge(tools, gateway)
	if err != nil {
		return nil, err
	}
	dispatcher, err := c2.NewDispatcher(c2Reg, gateway)
	if err != nil {
		return nil, err
	}
	knowledge, err := newKnowledgeStore(dataDir)
	if err != nil {
		return nil, err
	}

	return &qishaRuntime{
		tools:        tools,
		bridge:       bridge,
		c2:           c2Reg,
		dispatcher:   dispatcher,
		gateway:      gateway,
		recorder:     recorder,
		monitor:      defense.NewMonitor(),
		session:      sessionstate.NewStore(),
		toolsPath:    toolsPath,
		policy:       policyCfg,
		evidencePath: evidencePath,
		fileEvidence: fileEvidence,
		knowledge:    knowledge,
	}, nil
}

func loadQishaTools(dataDir string) (*mcpbridge.Registry, string, error) {
	if dataDir != "" {
		path := filepath.Join(dataDir, "qisha-tools.json")
		if _, err := os.Stat(path); err == nil {
			reg, lerr := mcpbridge.LoadConfigFile(path)
			if lerr != nil {
				return nil, path, fmt.Errorf("qisha tools: %w", lerr)
			}
			if aerr := lateral.RegisterADTools(reg, ""); aerr != nil {
				return nil, path, fmt.Errorf("qisha tools: %w", aerr)
			}
			if nerr := registerQishaNativeTools(reg); nerr != nil {
				return nil, path, fmt.Errorf("qisha native tools: %w", nerr)
			}
			return reg, path, nil
		} else if !os.IsNotExist(err) {
			return nil, path, fmt.Errorf("qisha tools: %w", err)
		}
	}
	reg, err := mcpbridge.CatalogRegistry()
	if err != nil {
		return nil, "builtin", fmt.Errorf("qisha tools: %w", err)
	}
	if aerr := lateral.RegisterADTools(reg, ""); aerr != nil {
		return nil, "builtin", fmt.Errorf("qisha tools: %w", aerr)
	}
	if nerr := registerQishaNativeTools(reg); nerr != nil {
		return nil, "builtin", fmt.Errorf("qisha native tools: %w", nerr)
	}
	return reg, "builtin", nil
}

// AddC2Backend lets a host register a concrete Sliver/Havoc/mesh client
// adapter. Adapters remain inert until the host supplies its own client.
func (rt *qishaRuntime) AddC2Backend(backend c2.Backend) error {
	if rt == nil || rt.c2 == nil {
		return errors.New("qisha runtime is unavailable")
	}
	return rt.c2.Register(backend)
}

func (s *Server) registerQishaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/qisha/status", s.qishaStatus)
	mux.HandleFunc("GET /api/qisha/tools", s.qishaTools)
	mux.HandleFunc("POST /api/qisha/mcp", s.qishaMCP)
	mux.HandleFunc("GET /api/qisha/evidence", s.qishaEvidence)
	mux.HandleFunc("GET /api/qisha/graph", s.qishaGraph)
	mux.HandleFunc("GET /api/qisha/session", s.qishaSession)
	mux.HandleFunc("GET /api/qisha/defense/alerts", s.qishaDefenseAlerts)
	mux.HandleFunc("GET /api/qisha/knowledge", s.qishaKnowledgeList)
	mux.HandleFunc("POST /api/qisha/knowledge", s.qishaKnowledgeImport)
	mux.HandleFunc("DELETE /api/qisha/knowledge/{id}", s.qishaKnowledgeDelete)
}

func (s *Server) qishaRuntimeOr503(w http.ResponseWriter) *qishaRuntime {
	if s == nil || s.qisha == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "qisha runtime is unavailable"})
		return nil
	}
	return s.qisha
}

func (s *Server) qishaStatus(w http.ResponseWriter, _ *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	mgr := sandbox.Default()
	evidence := map[string]any{"path": rt.evidencePath, "file": rt.fileEvidence}
	if rt.fileEvidence {
		n, err := execution.VerifyEvidence(rt.evidencePath)
		evidence["records"] = n
		evidence["verified"] = err == nil
		if err != nil {
			evidence["verify_error"] = err.Error()
		}
	}
	executionMode := "local"
	sandboxMode := "local"
	if mgr != nil {
		sandboxMode = string(mgr.Config().Mode)
		if mgr.Enabled() {
			executionMode = "docker"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ready":        true,
		"tools":        len(rt.tools.Tools()),
		"tools_source": rt.toolsPath,
		"policy":       rt.policy,
		"execution": map[string]any{
			"mode":   executionMode,
			"native": true,
		},
		"sandbox": map[string]any{
			"initialized": mgr != nil,
			"enabled":     mgr != nil && mgr.Enabled(),
			"mode":        sandboxMode,
		},
		"c2_backends": rt.c2.Names(),
		"evidence":    evidence,
		"knowledge":   rt.knowledge.Stats(),
		"direct_mode": true,
		"endpoints": map[string]string{
			"mcp":       "/api/qisha/mcp",
			"evidence":  "/api/qisha/evidence",
			"graph":     "/api/qisha/graph",
			"session":   "/api/qisha/session",
			"knowledge": "/api/qisha/knowledge",
		},
	})
}

type qishaToolView struct {
	mcpbridge.Tool
	Available    bool   `json:"available"`
	ResolvedPath string `json:"resolved_path,omitempty"`
	Backend      string `json:"backend,omitempty"`
	Availability string `json:"availability,omitempty"`
}

func qishaToolAvailability(tool mcpbridge.Tool) qishaToolView {
	view := qishaToolView{Tool: tool}
	switch {
	case tool.Command.Executable == nativeExecutable:
		view.Available = true
		view.Backend = "native"
		view.Availability = "builtin"
	case strings.HasPrefix(tool.Command.Executable, "c2."):
		view.Available = true
		view.Backend = "c2"
		view.Availability = "backend"
	default:
		path, err := exec.LookPath(tool.Command.Executable)
		if err != nil {
			view.Availability = "missing"
			view.Backend = "local"
		} else {
			view.Available = true
			view.ResolvedPath = path
			view.Availability = "installed"
			view.Backend = "local"
		}
	}
	return view
}

func (s *Server) qishaTools(w http.ResponseWriter, _ *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	tools := rt.tools.Tools()
	views := make([]qishaToolView, 0, len(tools))
	available := 0
	featured := 0
	for _, tool := range tools {
		view := qishaToolAvailability(tool)
		if view.Available {
			available++
		}
		if tool.Featured {
			featured++
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"server":    rt.tools.ServerName(),
		"source":    rt.toolsPath,
		"tools":     views,
		"total":     len(views),
		"available": available,
		"featured":  featured,
	})
}

func (s *Server) qishaMCP(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read MCP request: " + err.Error()})
		return
	}
	if len(body) > 1<<20 {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "MCP request exceeds 1 MiB"})
		return
	}
	reply, handled := rt.handleC2MCP(r.Context(), body)
	if !handled {
		reply = rt.bridge.HandleRPC(r.Context(), body)
	}
	rt.recordMCPCall(body, reply)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(reply)
}

type qishaCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	TaskID    string         `json:"task_id"`
	Target    string         `json:"target,omitempty"`
	Actor     string         `json:"actor,omitempty"`
	Approval  string         `json:"approval_id,omitempty"`
	DryRun    bool           `json:"dry_run,omitempty"`
}

// recordMCPCall stores successful tool output in the session store for reuse
// and compact summaries. Failures stay in the hash-chained evidence log.
func (rt *qishaRuntime) recordMCPCall(rawRequest, rawResponse []byte) {
	if rt == nil || rt.session == nil {
		return
	}
	var req mcpbridge.RPCRequest
	if err := json.Unmarshal(rawRequest, &req); err != nil || req.Method != "tools/call" {
		return
	}
	var params qishaCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" || strings.TrimSpace(params.TaskID) == "" {
		return
	}
	if params.DryRun {
		return
	}
	var resp struct {
		Result *struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(rawResponse, &resp); err != nil || resp.Result == nil || resp.Result.IsError || len(resp.Result.StructuredContent) == 0 || (len(resp.Error) > 0 && string(resp.Error) != "null") {
		return
	}
	var result execution.Result
	if err := json.Unmarshal(resp.Result.StructuredContent, &result); err != nil {
		return
	}
	tool, ok := rt.tools.Get(params.Name)
	if !ok {
		return
	}
	target := strings.TrimSpace(params.Target)
	if target == "" {
		if value, ok := params.Arguments[tool.TargetParam].(string); ok {
			target = strings.TrimSpace(value)
		}
	}
	args := make(map[string]any, len(params.Arguments)+1)
	for k, v := range params.Arguments {
		args[k] = v
	}
	if target != "" {
		args[tool.TargetParam] = target
	}
	argv, _ := mcpbridge.BuildArgs(tool, args)
	_, err := rt.session.PutCommand(sessionstate.CommandRecord{
		SessionID: params.TaskID,
		TaskID:    params.TaskID,
		Tool:      params.Name,
		Target:    target,
		Args:      argv,
		Backend:   "mcp",
		Risk:      string(tool.Risk),
		Output:    result.Output,
		ExitCode:  result.ExitCode,
		TimedOut:  result.TimedOut,
		Truncated: result.Truncated,
		Metadata:  map[string]string{"actor": params.Actor, "dry_run": strconv.FormatBool(params.DryRun)},
	})
	if err != nil {
		log.Printf("[qisha] record command: %v", err)
	}
}

func (s *Server) qishaEvidence(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "limit must be a positive integer"})
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}
	events, total, err := rt.readEvidence(limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := map[string]any{
		"path":     rt.evidencePath,
		"file":     rt.fileEvidence,
		"limit":    limit,
		"total":    total,
		"events":   events,
		"verified": false,
	}
	if rt.fileEvidence {
		n, verr := execution.VerifyEvidence(rt.evidencePath)
		out["records"] = n
		out["verified"] = verr == nil
		if verr != nil {
			out["verify_error"] = verr.Error()
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (rt *qishaRuntime) readEvidence(tail int) ([]execution.Event, int, error) {
	if rt == nil || !rt.fileEvidence || rt.evidencePath == "" {
		return []execution.Event{}, 0, nil
	}
	f, err := os.Open(rt.evidencePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []execution.Event{}, 0, nil
		}
		return nil, 0, fmt.Errorf("read evidence: %w", err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	events := make([]execution.Event, 0)
	total := 0
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var event execution.Event
		if err := json.Unmarshal(line, &event); err != nil {
			return nil, total, fmt.Errorf("evidence record %d: %w", total+1, err)
		}
		total++
		events = append(events, event)
		if tail > 0 && len(events) > tail {
			events = events[1:]
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, total, fmt.Errorf("scan evidence: %w", err)
	}
	return events, total, nil
}

func (s *Server) qishaGraph(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	events, total, err := rt.readEvidence(5000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	g := graph.NewGraph()
	relations := map[string]bool{}
	for _, ev := range events {
		if ev.Type != "execution.requested" || strings.TrimSpace(ev.Target) == "" || strings.TrimSpace(ev.Tool) == "" {
			continue
		}
		target, terr := g.UpsertAsset(graph.Asset{
			Kind: "target", Value: ev.Target, Source: "qisha-evidence", TaskID: ev.TaskID,
		})
		if terr != nil {
			continue
		}
		actorName := strings.TrimSpace(ev.Actor)
		if actorName == "" {
			actorName = "unknown"
		}
		actor, _ := g.UpsertAsset(graph.Asset{Kind: "actor", Value: actorName, Source: "qisha-evidence"})
		tool, _ := g.UpsertAsset(graph.Asset{Kind: "tool", Value: ev.Tool, Source: "qisha-evidence"})
		addRelation := func(from, to, rel string) {
			key := from + "\x00" + to + "\x00" + rel
			if relations[key] || from == "" || to == "" {
				return
			}
			relations[key] = true
			_, _ = g.Relate(from, to, rel, nil)
		}
		addRelation(actor.ID, target.ID, "tested")
		addRelation(tool.ID, target.ID, "executed_on")
	}
	snapshot := g.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"source":         "qisha-evidence",
		"evidence_total": total,
		"graph":          snapshot,
		"nodes":          len(snapshot.Nodes),
		"edges":          len(snapshot.Edges),
	})
}

func (s *Server) qishaSession(w http.ResponseWriter, _ *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": rt.session.Snapshot(false)})
}

func (s *Server) qishaDefenseAlerts(w http.ResponseWriter, _ *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": rt.monitor.Alerts()})
}
