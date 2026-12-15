package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrWorkflowInvalid     = errors.New("invalid workflow")
	ErrApprovalDenied      = errors.New("stage approval denied")
	ErrApprovalUnavailable = errors.New("stage approval handler is not configured")
)

// TaskInput is handed to a stage task. PreviousError is populated on retries,
// allowing a corrective retry after a failed attempt.
type TaskInput struct {
	WorkflowID    string
	Stage         string
	Task          string
	Role          string
	Attempt       int
	PreviousError string
	Previous      map[string]map[string]any
	Knowledge     *KnowledgeGraph
}

// TaskFunc runs one mission task and returns compact output for downstream
// stages. It must respect ctx cancellation.
type TaskFunc func(ctx context.Context, in TaskInput) (map[string]any, error)

// Task is one fan-out unit inside a stage.
type Task struct {
	Name string
	Role string
	Run  TaskFunc
}

// Stage groups tasks that fan out in parallel and fan in together. A stage's
// outputs become available to all later stages.
type Stage struct {
	Name            string
	Tasks           []Task
	RequireApproval bool
	ApprovalNote    string
}

// ApprovalRequest asks an operator/LLM reviewer whether a stage may run.
type ApprovalRequest struct {
	WorkflowID string
	Stage      string
	Tasks      []string
	Note       string
	Inputs     map[string]map[string]any
}

// Approver is the stage approval interface.
type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (bool, error)
}

// ApprovalFunc adapts a function to Approver.
type ApprovalFunc func(ctx context.Context, req ApprovalRequest) (bool, error)

func (f ApprovalFunc) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	return f(ctx, req)
}

// Workflow is an ordered collection of fan-out stages.
type Workflow struct {
	ID          string
	Stages      []Stage
	MaxAttempts int
	Backoff     time.Duration
	MaxParallel int
	Approver    Approver
	Knowledge   *KnowledgeGraph
}

// StageResult is the outcome of one stage.
type StageResult struct {
	Stage    string         `json:"stage"`
	Status   string         `json:"status"`
	Outputs  map[string]any `json:"outputs,omitempty"`
	Error    string         `json:"error,omitempty"`
	Attempts map[string]int `json:"attempts,omitempty"`
}

// WorkflowResult is the outcome of a run.
type WorkflowResult struct {
	WorkflowID string                    `json:"workflow_id"`
	Status     string                    `json:"status"`
	Stages     []StageResult             `json:"stages"`
	Outputs    map[string]map[string]any `json:"outputs,omitempty"`
}

// Validate checks stage/task structure before any handler is invoked.
func (w *Workflow) Validate() error {
	if w == nil {
		return fmt.Errorf("%w: workflow is nil", ErrWorkflowInvalid)
	}
	if strings.TrimSpace(w.ID) == "" {
		return fmt.Errorf("%w: workflow id is required", ErrWorkflowInvalid)
	}
	if len(w.Stages) == 0 {
		return fmt.Errorf("%w: at least one stage is required", ErrWorkflowInvalid)
	}
	stageNames := make(map[string]bool, len(w.Stages))
	taskNames := make(map[string]bool)
	for _, stage := range w.Stages {
		if strings.TrimSpace(stage.Name) == "" {
			return fmt.Errorf("%w: stage name is required", ErrWorkflowInvalid)
		}
		if stageNames[stage.Name] {
			return fmt.Errorf("%w: duplicate stage %q", ErrWorkflowInvalid, stage.Name)
		}
		stageNames[stage.Name] = true
		if len(stage.Tasks) == 0 {
			return fmt.Errorf("%w: stage %q has no tasks", ErrWorkflowInvalid, stage.Name)
		}
		seen := make(map[string]bool, len(stage.Tasks))
		for _, task := range stage.Tasks {
			if strings.TrimSpace(task.Name) == "" {
				return fmt.Errorf("%w: stage %q has a task without a name", ErrWorkflowInvalid, stage.Name)
			}
			if task.Run == nil {
				return fmt.Errorf("%w: task %s/%s has no handler", ErrWorkflowInvalid, stage.Name, task.Name)
			}
			if seen[task.Name] || taskNames[stage.Name+"/"+task.Name] {
				return fmt.Errorf("%w: duplicate task %q in stage %q", ErrWorkflowInvalid, task.Name, stage.Name)
			}
			seen[task.Name] = true
			taskNames[stage.Name+"/"+task.Name] = true
		}
	}
	if w.Backoff < 0 {
		return fmt.Errorf("%w: backoff must not be negative", ErrWorkflowInvalid)
	}
	if w.MaxParallel < 0 {
		return fmt.Errorf("%w: max_parallel must not be negative", ErrWorkflowInvalid)
	}
	return nil
}

// Run executes stages in order. Each stage fans out all tasks concurrently
// (bounded by MaxParallel), waits for all results (fan-in), stores outputs, and
// moves to the next stage only when every task succeeded.
func (w *Workflow) Run(ctx context.Context) (WorkflowResult, error) {
	if err := w.Validate(); err != nil {
		return WorkflowResult{Status: "failed"}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	result := WorkflowResult{
		WorkflowID: w.ID,
		Status:     "running",
		Stages:     make([]StageResult, 0, len(w.Stages)),
		Outputs:    make(map[string]map[string]any),
	}
	maxAttempts := w.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}
	backoff := w.Backoff
	if backoff == 0 {
		backoff = 100 * time.Millisecond
	}

	for _, stage := range w.Stages {
		if err := ctx.Err(); err != nil {
			result.Status = "failed"
			return result, err
		}
		if stage.RequireApproval {
			if w.Approver == nil {
				result.Status = "denied"
				res := StageResult{Stage: stage.Name, Status: "denied", Error: ErrApprovalUnavailable.Error()}
				result.Stages = append(result.Stages, res)
				return result, fmt.Errorf("%w: stage %s", ErrApprovalUnavailable, stage.Name)
			}
			taskNames := make([]string, 0, len(stage.Tasks))
			for _, task := range stage.Tasks {
				taskNames = append(taskNames, task.Name)
			}
			ok, err := w.Approver.Approve(ctx, ApprovalRequest{
				WorkflowID: w.ID,
				Stage:      stage.Name,
				Tasks:      taskNames,
				Note:       stage.ApprovalNote,
				Inputs:     copyOutputs(result.Outputs),
			})
			if err != nil {
				result.Status = "failed"
				res := StageResult{Stage: stage.Name, Status: "denied", Error: "approval error: " + err.Error()}
				result.Stages = append(result.Stages, res)
				return result, fmt.Errorf("stage %s approval: %w", stage.Name, err)
			}
			if !ok {
				result.Status = "denied"
				res := StageResult{Stage: stage.Name, Status: "denied", Error: ErrApprovalDenied.Error()}
				result.Stages = append(result.Stages, res)
				return result, fmt.Errorf("%w: stage %s", ErrApprovalDenied, stage.Name)
			}
		}

		stageRes, err := w.runStage(ctx, stage, result.Outputs, maxAttempts, backoff)
		result.Stages = append(result.Stages, stageRes)
		if stageRes.Outputs != nil {
			result.Outputs[stage.Name] = copyOutputMap(stageRes.Outputs)
		}
		if err != nil {
			result.Status = "failed"
			return result, err
		}
	}
	result.Status = "succeeded"
	return result, nil
}

func (w *Workflow) runStage(ctx context.Context, stage Stage, previous map[string]map[string]any, maxAttempts int, backoff time.Duration) (StageResult, error) {
	stageRes := StageResult{
		Stage:    stage.Name,
		Status:   "running",
		Outputs:  make(map[string]any, len(stage.Tasks)),
		Attempts: make(map[string]int, len(stage.Tasks)),
	}
	taskErrs := make([]error, len(stage.Tasks))
	taskOutputs := make([]map[string]any, len(stage.Tasks))
	taskAttempts := make([]int, len(stage.Tasks))

	var wg sync.WaitGroup
	var sem chan struct{}
	if w.MaxParallel > 0 {
		sem = make(chan struct{}, w.MaxParallel)
	}
	for i := range stage.Tasks {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if sem != nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					taskErrs[index] = ctx.Err()
					return
				}
			}
			task := stage.Tasks[index]
			prevError := ""
			for attempt := 0; attempt < maxAttempts; attempt++ {
				if err := ctx.Err(); err != nil {
					taskErrs[index] = err
					return
				}
				taskAttempts[index] = attempt + 1
				output, err := invokeTask(ctx, task, TaskInput{
					WorkflowID:    w.ID,
					Stage:         stage.Name,
					Task:          task.Name,
					Role:          task.Role,
					Attempt:       attempt + 1,
					PreviousError: prevError,
					Previous:      copyOutputs(previous),
					Knowledge:     w.Knowledge,
				})
				if err == nil {
					taskOutputs[index] = output
					taskErrs[index] = nil
					return
				}
				taskErrs[index] = fmt.Errorf("task %s/%s attempt %d: %w", stage.Name, task.Name, attempt+1, err)
				prevError = err.Error()
				if attempt+1 < maxAttempts {
					wait := backoff * time.Duration(1<<attempt)
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						taskErrs[index] = ctx.Err()
						return
					case <-timer.C:
					}
				}
			}
		}(i)
	}
	wg.Wait()

	var errs []error
	for i, task := range stage.Tasks {
		stageRes.Attempts[task.Name] = taskAttempts[i]
		if taskErrs[i] != nil {
			errs = append(errs, taskErrs[i])
			continue
		}
		if taskOutputs[i] == nil {
			taskOutputs[i] = map[string]any{}
		}
		stageRes.Outputs[task.Name] = copyOutputMap(taskOutputs[i])
	}
	if len(errs) > 0 {
		joined := errors.Join(errs...)
		stageRes.Status = "failed"
		stageRes.Error = joined.Error()
		return stageRes, fmt.Errorf("stage %s: %w", stage.Name, joined)
	}
	stageRes.Status = "succeeded"
	return stageRes, nil
}

func invokeTask(ctx context.Context, task Task, input TaskInput) (output map[string]any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("task handler panicked: %v", recovered)
			output = nil
		}
	}()
	return task.Run(ctx, input)
}

func copyOutputs(in map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(in))
	for stage, tasks := range in {
		stageCopy := make(map[string]any, len(tasks))
		for task, value := range tasks {
			stageCopy[task] = copyValue(value)
		}
		out[stage] = stageCopy
	}
	return out
}

func copyOutputMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = copyValue(v)
	}
	return out
}

func copyValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = copyValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = copyValue(item)
		}
		return out
	case []string:
		return append([]string(nil), value...)
	default:
		return v
	}
}
