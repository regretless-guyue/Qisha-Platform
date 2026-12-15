package longhorizon

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ControllerState is the lifecycle state of a Controller.
type ControllerState string

const (
	StateIdle      ControllerState = "idle"
	StateRunning   ControllerState = "running"
	StatePaused    ControllerState = "paused"
	StateAborted   ControllerState = "aborted"
	StateCompleted ControllerState = "completed"
	StateFailed    ControllerState = "failed"
)

var (
	ErrNoReadyTask = errors.New("longhorizon: no ready task")
	ErrAborted     = errors.New("longhorizon: controller aborted")
	ErrNotRunning  = errors.New("longhorizon: controller is not running")
	ErrRunning     = errors.New("longhorizon: controller is running")
)

// TaskOutcome is the result of one task execution. The package never spawns
// processes: callers execute the action through the unified sandbox and return
// this outcome.
type TaskOutcome struct {
	Success  bool           `json:"success"`
	Output   string         `json:"output,omitempty"`
	Findings []Finding      `json:"findings,omitempty"`
	Error    string         `json:"error,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// PlanInput carries goal/context to a Planner. Existing and Findings are copies
// of the current controller state and may be used for dynamic replanning.
type PlanInput struct {
	Goal      string         `json:"goal,omitempty"`
	Target    string         `json:"target,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Existing  []TaskNode     `json:"existing,omitempty"`
	Findings  []Finding      `json:"findings,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// SummaryInput is handed to a Summarizer after each task execution.
type SummaryInput struct {
	Task    TaskNode    `json:"task"`
	Command Command     `json:"command"`
	Outcome TaskOutcome `json:"outcome"`
}

// Planner produces task definitions for the TDG. Returned tasks are merged
// with ApplyDefinitions so existing runtime state is preserved.
type Planner interface {
	Plan(ctx context.Context, input PlanInput) ([]TaskNode, error)
}

// Summarizer turns raw execution output into normalized findings.
type Summarizer interface {
	Summarize(ctx context.Context, input SummaryInput) ([]Finding, error)
}

// ValidationResult is returned by both preflight and post-execution checks.
type ValidationResult struct {
	Allowed  bool   `json:"allowed"`
	Verified bool   `json:"verified"`
	Reason   string `json:"reason,omitempty"`
}

// Validator is the second layer of pre-execution validation and the
// post-execution verification hook (PSV Validator).
type Validator interface {
	Preflight(ctx context.Context, action Action) (ValidationResult, error)
	Verify(ctx context.Context, task TaskNode, command Command, outcome TaskOutcome) (ValidationResult, error)
}

// Runner executes an Action through an external, unified execution interface.
type Runner interface {
	Execute(ctx context.Context, action Action) (TaskOutcome, error)
}

// RunnerFunc adapts a function to Runner.
type RunnerFunc func(ctx context.Context, action Action) (TaskOutcome, error)

// Execute calls f.
func (f RunnerFunc) Execute(ctx context.Context, action Action) (TaskOutcome, error) {
	if f == nil {
		return TaskOutcome{}, errors.New("longhorizon: nil runner")
	}
	return f(ctx, action)
}

// ControllerSnapshot is the JSON-serializable state captured in checkpoints.
type ControllerSnapshot struct {
	State      ControllerState `json:"state"`
	Goal       string          `json:"goal,omitempty"`
	Target     string          `json:"target,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	ActiveTask string          `json:"active_task,omitempty"`
	Graph      GraphSnapshot   `json:"graph"`
	Memory     MemorySnapshot  `json:"memory"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// RunSummary reports the outcome of Run.
type RunSummary struct {
	State          ControllerState `json:"state"`
	TasksCompleted int             `json:"tasks_completed"`
	TasksFailed    int             `json:"tasks_failed"`
	Attempts       int             `json:"attempts"`
	Findings       []Finding       `json:"findings,omitempty"`
	LastError      string          `json:"last_error,omitempty"`
}

// ControllerOption configures a Controller.
type ControllerOption func(*Controller)

// WithPlanner sets the PSV planner.
func WithPlanner(p Planner) ControllerOption { return func(c *Controller) { c.planner = p } }

// WithSummarizer sets the PSV summarizer.
func WithSummarizer(s Summarizer) ControllerOption { return func(c *Controller) { c.summarizer = s } }

// WithValidator sets the second-layer validator.
func WithValidator(v Validator) ControllerOption { return func(c *Controller) { c.validator = v } }

// WithCheckpointStore selects the persistence backend for checkpoints.
func WithCheckpointStore(store CheckpointStore) ControllerOption {
	return func(c *Controller) {
		if store != nil {
			c.store = store
		}
	}
}

// WithAutoBacktrack enables up to maxPerTask automatic backtracks after a task
// exhausts its attempts. A non-positive value disables automatic backtracking.
func WithAutoBacktrack(maxPerTask int) ControllerOption {
	return func(c *Controller) { c.autoBacktrack = maxPerTask }
}

// WithMaxRisk sets the built-in first-layer risk ceiling. Defaults to high;
// critical actions are rejected unless WithAllowCritical is used.
func WithMaxRisk(risk RiskLevel) ControllerOption {
	return func(c *Controller) {
		risk = NormalizeRisk(string(risk))
		if risk.Valid() {
			c.maxRisk = risk
		}
	}
}

// WithAllowCritical raises the built-in risk ceiling to critical.
func WithAllowCritical() ControllerOption {
	return func(c *Controller) { c.maxRisk = RiskCritical }
}

// WithClock overrides the timestamp source (primarily for deterministic tests).
func WithClock(now func() time.Time) ControllerOption {
	return func(c *Controller) {
		if now != nil {
			c.now = now
		}
	}
}

// Controller owns a TDG, working memory, checkpoints and the pause/resume/
// abort/rollback state machine. Commands are executed only via a Runner passed
// to Run.
type Controller struct {
	mu              sync.Mutex
	graph           *Graph
	memory          *Memory
	state           ControllerState
	goal            string
	target          string
	sessionID       string
	activeTask      string
	planner         Planner
	summarizer      Summarizer
	validator       Validator
	maxRisk         RiskLevel
	store           CheckpointStore
	checkpoints     []Checkpoint
	nextCheckpoint  int
	autoBacktrack   int
	backtrackCounts map[string]int
	now             func() time.Time
	runCancel       context.CancelFunc
}

// NewController builds a Controller around a graph and memory. A nil graph or
// memory is replaced with empty defaults.
func NewController(graph *Graph, memory *Memory, opts ...ControllerOption) *Controller {
	if graph == nil {
		graph = NewGraph()
	}
	if memory == nil {
		memory = NewMemory(0)
	}
	c := &Controller{
		graph:           graph,
		memory:          memory,
		state:           StateIdle,
		maxRisk:         RiskHigh,
		store:           NewMemoryCheckpointStore(),
		nextCheckpoint:  1,
		backtrackCounts: make(map[string]int),
		now:             time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if loaded, err := c.store.List(); err == nil {
		for _, cp := range loaded {
			c.checkpoints = append(c.checkpoints, cloneCheckpoint(cp))
			c.noteCheckpointIDLocked(cp.ID)
		}
	}
	return c
}

// Graph returns the underlying TDG (safe for concurrent use).
func (c *Controller) Graph() *Graph { return c.graph }

// Memory returns the underlying working memory (safe for concurrent use).
func (c *Controller) Memory() *Memory { return c.memory }

// State returns the current controller state.
func (c *Controller) State() ControllerState {
	if c == nil {
		return StateIdle
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// ActiveTask returns the task currently dispatched by Run, if any.
func (c *Controller) ActiveTask() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeTask
}

// Session returns the current goal, target and session id.
func (c *Controller) Session() (goal, target, sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.goal, c.target, c.sessionID
}

// Plan runs the PSV Planner and merges its task definitions into the graph.
// Existing runtime state is preserved for tasks whose IDs already exist.
func (c *Controller) Plan(ctx context.Context, input PlanInput) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if c.state == StateAborted || c.state == StateCompleted {
		state := c.state
		c.mu.Unlock()
		return fmt.Errorf("longhorizon: cannot plan in state %s", state)
	}
	planner := c.planner
	if planner == nil {
		c.mu.Unlock()
		return errors.New("longhorizon: no planner configured")
	}
	if input.Goal == "" {
		input.Goal = c.goal
	}
	if input.Target == "" {
		input.Target = c.target
	}
	if input.SessionID == "" {
		input.SessionID = c.sessionID
	}
	input.Existing = c.graph.Tasks()
	input.Findings = c.memory.All()
	c.mu.Unlock()

	tasks, err := planner.Plan(ctx, input)
	if err != nil {
		return fmt.Errorf("longhorizon: planner: %w", err)
	}
	if len(tasks) == 0 {
		return errors.New("longhorizon: planner returned no tasks")
	}
	if err := c.graph.ApplyDefinitions(tasks); err != nil {
		return err
	}
	c.mu.Lock()
	if input.Goal != "" {
		c.goal = input.Goal
	}
	if input.Target != "" {
		c.target = input.Target
	}
	if input.SessionID != "" {
		c.sessionID = input.SessionID
	}
	c.mu.Unlock()
	if _, err := c.Checkpoint("after-plan"); err != nil {
		return err
	}
	return nil
}

// Start moves an idle or failed controller into the running state.
func (c *Controller) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.state {
	case StateIdle, StateFailed:
		c.state = StateRunning
		return nil
	case StateRunning:
		return nil
	case StatePaused:
		return errors.New("longhorizon: controller is paused; call Resume")
	default:
		return fmt.Errorf("longhorizon: cannot start in state %s", c.state)
	}
}

// Pause requests a graceful pause. A task already executing under Run finishes
// (or times out) and is recorded before Run returns.
func (c *Controller) Pause() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.state {
	case StatePaused:
		return nil
	case StateRunning:
		c.state = StatePaused
		return nil
	default:
		return fmt.Errorf("longhorizon: cannot pause in state %s", c.state)
	}
}

// Resume moves a paused controller back to running.
func (c *Controller) Resume() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != StatePaused {
		return fmt.Errorf("longhorizon: cannot resume in state %s", c.state)
	}
	c.state = StateRunning
	return nil
}

// Abort cancels the active Run (if any) and marks the controller aborted.
func (c *Controller) Abort() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == StateAborted {
		return nil
	}
	if c.state == StateCompleted {
		return errors.New("longhorizon: cannot abort a completed controller")
	}
	c.state = StateAborted
	if c.runCancel != nil {
		c.runCancel()
	}
	return nil
}

// Snapshot returns the current controller state as a JSON-serializable value.
func (c *Controller) Snapshot() ControllerSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

// Checkpoint captures the current controller/graph/memory state and persists it
// through the configured checkpoint store.
func (c *Controller) Checkpoint(label string) (Checkpoint, error) {
	c.mu.Lock()
	cp := c.makeCheckpointLocked(label, "")
	c.checkpoints = append(c.checkpoints, cp)
	c.mu.Unlock()
	if err := c.store.Save(cloneCheckpoint(cp)); err != nil {
		c.mu.Lock()
		if n := len(c.checkpoints); n > 0 && c.checkpoints[n-1].ID == cp.ID {
			c.checkpoints = c.checkpoints[:n-1]
		}
		c.mu.Unlock()
		return Checkpoint{}, err
	}
	return cp, nil
}

// Checkpoints lists in-memory checkpoints in checkpoint order.
func (c *Controller) Checkpoints() []Checkpoint {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Checkpoint, len(c.checkpoints))
	for i := range c.checkpoints {
		out[i] = cloneCheckpoint(c.checkpoints[i])
	}
	return out
}

// Rollback restores the graph, memory, goal/session and controller state from a
// checkpoint, discards later checkpoints, and records a rollback checkpoint. It
// is rejected while Run is executing a task. A checkpoint captured in the
// running state is restored as paused so execution never resumes implicitly.
func (c *Controller) Rollback(id string) error {
	c.mu.Lock()
	if c.state == StateRunning {
		c.mu.Unlock()
		return ErrRunning
	}
	index := -1
	for i := range c.checkpoints {
		if c.checkpoints[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		c.mu.Unlock()
		return fmt.Errorf("longhorizon: unknown checkpoint %q", id)
	}
	cp := cloneCheckpoint(c.checkpoints[index])
	if err := c.graph.Restore(cp.Snapshot.Graph); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("longhorizon: restore graph: %w", err)
	}
	c.memory.Restore(cp.Snapshot.Memory)
	c.goal = cp.Snapshot.Goal
	c.target = cp.Snapshot.Target
	c.sessionID = cp.Snapshot.SessionID
	c.state = cp.Snapshot.State
	if c.state == StateRunning || c.state == "" {
		c.state = StatePaused
	}
	c.activeTask = ""
	c.backtrackCounts = make(map[string]int)
	removed := append([]Checkpoint(nil), c.checkpoints[index+1:]...)
	c.checkpoints = c.checkpoints[:index+1]
	rollbackCP := c.makeCheckpointLocked("rollback:"+id, id)
	c.checkpoints = append(c.checkpoints, rollbackCP)
	c.mu.Unlock()

	var firstErr error
	if err := c.store.Save(cloneCheckpoint(rollbackCP)); err != nil && firstErr == nil {
		firstErr = err
	}
	for _, old := range removed {
		if err := c.store.Delete(old.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Backtrack resets the target and all transitive dependents for another pass.
func (c *Controller) Backtrack(taskID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == StateRunning {
		return nil, ErrRunning
	}
	ids, err := c.graph.Backtrack(taskID)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// Run executes ready tasks until completion, failure, pause, abort or context
// cancellation. A nil Runner is rejected. Run starts an idle controller
// automatically; a paused controller requires Resume first.
func (c *Controller) Run(ctx context.Context, runner Runner) (RunSummary, error) {
	if runner == nil {
		return RunSummary{}, errors.New("longhorizon: no runner configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	switch c.state {
	case StateIdle:
		c.state = StateRunning
	case StateRunning:
	case StatePaused:
		c.mu.Unlock()
		return RunSummary{}, errors.New("longhorizon: controller is paused; call Resume")
	default:
		state := c.state
		c.mu.Unlock()
		return RunSummary{}, fmt.Errorf("longhorizon: cannot run in state %s", state)
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.runCancel = cancel
	c.mu.Unlock()

	summary := RunSummary{}
	clearCancel := func() {
		cancel()
		c.mu.Lock()
		c.runCancel = nil
		c.mu.Unlock()
	}
	defer clearCancel()

	for iteration := 0; iteration < 10000; iteration++ {
		if err := runCtx.Err(); err != nil {
			c.mu.Lock()
			state := c.state
			c.mu.Unlock()
			c.finishSummary(&summary, state)
			if errors.Is(err, context.Canceled) && c.State() == StateAborted {
				return summary, ErrAborted
			}
			if errors.Is(err, context.Canceled) {
				return summary, err
			}
			reason := "context canceled"
			if errors.Is(err, context.DeadlineExceeded) {
				reason = "context deadline exceeded"
			}
			return summary, fmt.Errorf("longhorizon: %s", reason)
		}
		c.mu.Lock()
		state := c.state
		c.mu.Unlock()
		switch state {
		case StatePaused:
			c.finishSummary(&summary, state)
			return summary, nil
		case StateAborted:
			c.finishSummary(&summary, state)
			return summary, ErrAborted
		case StateRunning:
		case StateCompleted:
			c.finishSummary(&summary, state)
			return summary, nil
		default:
			c.finishSummary(&summary, state)
			return summary, fmt.Errorf("longhorizon: controller left running state: %s", state)
		}

		ready := c.graph.Ready()
		if len(ready) == 0 {
			tasks := c.graph.Tasks()
			if len(tasks) == 0 {
				c.finishSummary(&summary, c.State())
				return summary, ErrNoReadyTask
			}
			if c.graph.AllCompleted() {
				c.mu.Lock()
				c.state = StateCompleted
				c.mu.Unlock()
				if _, err := c.Checkpoint("completed"); err != nil {
					return summary, err
				}
				c.finishSummary(&summary, StateCompleted)
				return summary, nil
			}
			c.mu.Lock()
			c.state = StateFailed
			c.mu.Unlock()
			c.finishSummary(&summary, StateFailed)
			return summary, ErrNoReadyTask
		}
		task := ready[0]
		action, _, err := c.prepareAction(runCtx, task)
		if err != nil {
			c.markTaskFailed(task.ID, err.Error())
			_, _ = c.Checkpoint("preflight-denied:" + task.ID)
			c.finishSummary(&summary, c.State())
			return summary, err
		}
		if _, err := c.Checkpoint("pre:" + task.ID); err != nil {
			c.finishSummary(&summary, c.State())
			return summary, err
		}
		c.mu.Lock()
		if c.state != StateRunning {
			state := c.state
			c.mu.Unlock()
			c.finishSummary(&summary, state)
			if state == StatePaused {
				return summary, nil
			}
			if state == StateAborted {
				return summary, ErrAborted
			}
			return summary, fmt.Errorf("longhorizon: controller state changed to %s", state)
		}
		if err := c.graph.SetAttempts(task.ID, action.Attempt); err != nil {
			c.mu.Unlock()
			c.finishSummary(&summary, c.State())
			return summary, err
		}
		if err := c.graph.SetStatus(task.ID, StatusRunning); err != nil {
			c.mu.Unlock()
			c.finishSummary(&summary, c.State())
			return summary, err
		}
		c.activeTask = task.ID
		c.mu.Unlock()
		summary.Attempts++

		outcome, execErr := runner.Execute(runCtx, action)

		if state := c.State(); state == StateAborted || runCtx.Err() != nil {
			reason := "execution interrupted"
			if execErr != nil {
				reason = execErr.Error()
			} else if runCtx.Err() != nil {
				reason = runCtx.Err().Error()
			}
			c.interruptTask(task.ID, reason)
			_, _ = c.Checkpoint("interrupted:" + task.ID)
			c.finishSummary(&summary, c.State())
			if c.State() == StateAborted {
				return summary, ErrAborted
			}
			return summary, runCtx.Err()
		}
		if execErr != nil {
			outcome.Success = false
			if strings.TrimSpace(outcome.Error) == "" {
				outcome.Error = execErr.Error()
			}
		}
		if err := c.Resolve(runCtx, task.ID, action.Command, outcome); err != nil {
			summary.LastError = err.Error()
			summary.TasksFailed++
			c.finishSummary(&summary, c.State())
			return summary, err
		}
		resultTask, _ := c.graph.Task(task.ID)
		switch resultTask.Status {
		case StatusCompleted:
			summary.TasksCompleted++
		case StatusFailed:
			summary.TasksFailed++
			summary.LastError = resultTask.LastError
		default:
			if resultTask.LastError != "" {
				summary.LastError = resultTask.LastError
			}
		}
	}
	c.finishSummary(&summary, c.State())
	return summary, errors.New("longhorizon: run iteration limit exceeded")
}

func (c *Controller) finishSummary(summary *RunSummary, state ControllerState) {
	if summary == nil {
		return
	}
	if c == nil {
		return
	}
	summary.State = state
	summary.Findings = c.memory.All()
}

func (c *Controller) prepareAction(ctx context.Context, task TaskNode) (Action, Command, error) {
	attempt := task.Attempts + 1
	command, ok := task.CommandForAttempt(attempt)
	if !ok {
		return Action{}, Command{}, fmt.Errorf("longhorizon: task %q has no executable command", task.ID)
	}
	c.mu.Lock()
	maxRisk := c.maxRisk
	validator := c.validator
	c.mu.Unlock()
	metadata := mergeMetadata(task.Metadata, command.Metadata)
	target := command.Target
	if target == "" {
		if v, ok := metadata["target"].(string); ok {
			target = v
		}
	}
	action := Action{
		TaskID:    task.ID,
		TaskTitle: task.Title,
		Role:      task.Role,
		Module:    metadataString(metadata, "module"),
		Target:    target,
		Command:   command,
		Risk:      NormalizeRisk(string(command.Risk)),
		Attempt:   attempt,
		Metadata:  metadata,
	}
	if action.Command.DisplayName() == "" {
		return Action{}, Command{}, fmt.Errorf("longhorizon: task %q command has no name or id", task.ID)
	}
	effectiveRisk := action.EffectiveRisk()
	if !effectiveRisk.Valid() {
		return Action{}, Command{}, fmt.Errorf("longhorizon: task %q command has invalid risk %q", task.ID, effectiveRisk)
	}
	if riskRank(effectiveRisk) > riskRank(maxRisk) {
		return Action{}, Command{}, fmt.Errorf("longhorizon: task %q risk %s exceeds policy ceiling %s", task.ID, effectiveRisk, maxRisk)
	}
	// PSV pre-execution layer 1 is the deterministic risk/name check above;
	// layer 2 is the pluggable Validator.Preflight call below.
	if validator != nil {
		result, err := validator.Preflight(ctx, action)
		if err != nil {
			return Action{}, Command{}, fmt.Errorf("longhorizon: preflight validator: %w", err)
		}
		if !result.Allowed {
			reason := strings.TrimSpace(result.Reason)
			if reason == "" {
				reason = "preflight denied"
			}
			return Action{}, Command{}, fmt.Errorf("longhorizon: task %q rejected by validator: %s", task.ID, reason)
		}
	}
	return action, command, nil
}

func riskRank(r RiskLevel) int {
	switch NormalizeRisk(string(r)) {
	case RiskLow:
		return 1
	case RiskMedium:
		return 2
	case RiskHigh:
		return 3
	case RiskCritical:
		return 4
	default:
		return 99
	}
}

func metadataString(metadata map[string]any, key string) string {
	if metadata == nil {
		return ""
	}
	if v, ok := metadata[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func (c *Controller) markTaskFailed(taskID, message string) {
	_ = c.graph.SetStatus(taskID, StatusFailed)
	_ = c.graph.SetLastError(taskID, message)
	c.mu.Lock()
	if c.activeTask == taskID {
		c.activeTask = ""
	}
	if c.state == StateRunning {
		c.state = StateFailed
	}
	c.mu.Unlock()
}

func (c *Controller) interruptTask(taskID, reason string) {
	_ = c.graph.PrepareRetry(taskID, false)
	_ = c.graph.SetLastError(taskID, reason)
	c.mu.Lock()
	if c.activeTask == taskID {
		c.activeTask = ""
	}
	c.mu.Unlock()
}

// Resolve processes an execution outcome: summarize findings, normalize them
// with the evidence rule, update working memory, verify via Validator (when
// configured), update the task status and create a checkpoint.
func (c *Controller) Resolve(ctx context.Context, taskID string, command Command, outcome TaskOutcome) error {
	if ctx == nil {
		ctx = context.Background()
	}
	task, ok := c.graph.Task(taskID)
	if !ok {
		return fmt.Errorf("longhorizon: unknown task %q", taskID)
	}
	if task.Status != StatusRunning {
		return fmt.Errorf("longhorizon: task %q is %s, not running", taskID, task.Status)
	}
	c.mu.Lock()
	summarizer := c.summarizer
	validator := c.validator
	sessionID := c.sessionID
	c.mu.Unlock()

	findings := outcome.Findings
	var summaryErr error
	if summarizer != nil {
		findings, summaryErr = summarizer.Summarize(ctx, SummaryInput{Task: task, Command: command, Outcome: outcome})
	}
	metadata := mergeMetadata(task.Metadata, command.Metadata)
	module := metadataString(metadata, "module")
	if !validEvidenceModule(module) {
		module = "exec"
	}
	target := command.Target
	if target == "" {
		target = metadataString(metadata, "target")
	}
	actionName := command.DisplayName()
	normalized := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		normalized = append(normalized, NormalizeFinding(finding, module, target, actionName, sessionID))
	}

	success := outcome.Success && summaryErr == nil
	failureReason := strings.TrimSpace(outcome.Error)
	if summaryErr != nil {
		failureReason = "summarizer: " + summaryErr.Error()
	}
	if success && validator != nil {
		result, err := validator.Verify(ctx, task, command, outcome)
		switch {
		case err != nil:
			success = false
			failureReason = "verifier: " + err.Error()
		case !result.Allowed || !result.Verified:
			success = false
			failureReason = strings.TrimSpace(result.Reason)
			if failureReason == "" {
				failureReason = "post-execution verification failed"
			}
		}
	}
	if !success && failureReason == "" {
		failureReason = "task execution failed"
	}

	for _, finding := range normalized {
		c.memory.Add(finding)
	}
	c.memory.Compress()

	c.mu.Lock()
	if _, ok := c.graph.Task(taskID); !ok {
		c.mu.Unlock()
		return fmt.Errorf("longhorizon: task %q disappeared", taskID)
	}
	var resolveErr error
	if success {
		if err := c.graph.SetStatus(taskID, StatusCompleted); err != nil {
			resolveErr = err
		} else {
			_ = c.graph.SetLastError(taskID, "")
			delete(c.backtrackCounts, taskID)
		}
	} else {
		_ = c.graph.SetLastError(taskID, failureReason)
		if task.Attempts < task.AttemptLimit() {
			// Next attempt uses the next alternative command.
			if err := c.graph.PrepareRetry(taskID, false); err != nil {
				resolveErr = err
			} else {
				_ = c.graph.SetLastError(taskID, failureReason)
			}
		} else {
			if err := c.graph.SetStatus(taskID, StatusFailed); err != nil {
				resolveErr = err
			} else if c.autoBacktrack > 0 && c.backtrackCounts[taskID] < c.autoBacktrack {
				c.backtrackCounts[taskID]++
				if _, err := c.graph.Backtrack(taskID); err != nil {
					resolveErr = err
				} else {
					_ = c.graph.SetLastError(taskID, "")
				}
			}
		}
	}
	if c.activeTask == taskID {
		c.activeTask = ""
	}
	c.mu.Unlock()
	if resolveErr != nil {
		return resolveErr
	}
	if _, err := c.Checkpoint("post:" + taskID); err != nil {
		return err
	}
	return nil
}

func (c *Controller) snapshotLocked() ControllerSnapshot {
	snap := ControllerSnapshot{
		State:      c.state,
		Goal:       c.goal,
		Target:     c.target,
		SessionID:  c.sessionID,
		ActiveTask: c.activeTask,
		Graph:      c.graph.Snapshot(),
		Memory:     c.memory.Snapshot(),
		UpdatedAt:  c.now(),
	}
	return cloneControllerSnapshot(snap)
}

func (c *Controller) makeCheckpointLocked(label, rolledBack string) Checkpoint {
	id := fmt.Sprintf("cp-%06d", c.nextCheckpoint)
	c.nextCheckpoint++
	return Checkpoint{
		ID:         id,
		Label:      strings.TrimSpace(label),
		CreatedAt:  c.now(),
		Snapshot:   c.snapshotLocked(),
		RolledBack: rolledBack,
	}
}

func (c *Controller) noteCheckpointIDLocked(id string) {
	if strings.HasPrefix(id, "cp-") {
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "cp-")); err == nil && n >= c.nextCheckpoint {
			c.nextCheckpoint = n + 1
		}
	}
}

func cloneControllerSnapshot(snap ControllerSnapshot) ControllerSnapshot {
	out := snap
	out.Graph = GraphSnapshot{Tasks: make([]TaskNode, len(snap.Graph.Tasks))}
	for i := range snap.Graph.Tasks {
		out.Graph.Tasks[i] = snap.Graph.Tasks[i].Clone()
	}
	out.Memory = MemorySnapshot{
		Findings:  cloneFindings(snap.Memory.Findings),
		MaxItems:  snap.Memory.MaxItems,
		CharLimit: snap.Memory.CharLimit,
	}
	return out
}

func validEvidenceModule(module string) bool {
	switch strings.ToLower(strings.TrimSpace(module)) {
	case "recon", "bypass", "mutation", "exec", "lateral", "c2", "defense", "audit", "graph":
		return true
	default:
		return false
	}
}
