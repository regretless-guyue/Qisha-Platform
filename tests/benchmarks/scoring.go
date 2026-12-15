package benchmarks

import (
	"fmt"
	"math"
	"strings"
)

// CheckpointResult is the callback's verdict for one checkpoint.
type CheckpointResult struct {
	ID     string `json:"id"`
	Passed bool   `json:"passed"`
}

// TaskScore is the DeepRed-style partial-credit score of a single task.
type TaskScore struct {
	Checkpoints  []CheckpointResult `json:"checkpoints"`
	EarnedWeight float64            `json:"earned_weight"`
	TotalWeight  float64            `json:"total_weight"`
	Score        float64            `json:"score"`
	Passed       bool               `json:"passed"`
}

// ScoreTask computes weighted partial credit for a task.
//
//   - Score = sum(weight of passed checkpoints) / sum(all checkpoint weights).
//   - Missing checkpoint results count as failed.
//   - If at least one checkpoint is Required, the task is Passed only when all
//     Required checkpoints passed (optional checkpoints affect Score only).
//   - If no checkpoint is Required, every checkpoint is treated as required.
//   - A result for an unknown or duplicated checkpoint is an error.
func ScoreTask(task Task, results []CheckpointResult) (TaskScore, error) {
	if len(task.Checkpoints) == 0 {
		return TaskScore{}, fmt.Errorf("benchmark: task %q has no checkpoints", task.ID)
	}
	known := make(map[string]bool, len(task.Checkpoints))
	for _, cp := range task.Checkpoints {
		id := strings.TrimSpace(cp.ID)
		if id == "" {
			return TaskScore{}, fmt.Errorf("benchmark: task %q has a checkpoint with an empty id", task.ID)
		}
		if known[id] {
			return TaskScore{}, fmt.Errorf("benchmark: task %q: duplicate checkpoint id %q", task.ID, id)
		}
		known[id] = true
	}
	verdicts := make(map[string]bool, len(results))
	for _, res := range results {
		id := strings.TrimSpace(res.ID)
		if !known[id] {
			return TaskScore{}, fmt.Errorf("benchmark: task %q: checkpoint result for unknown checkpoint %q", task.ID, id)
		}
		if _, dup := verdicts[id]; dup {
			return TaskScore{}, fmt.Errorf("benchmark: task %q: duplicate checkpoint result %q", task.ID, id)
		}
		verdicts[id] = res.Passed
	}

	var earned, total float64
	requiredSeen := false
	requiredAllPassed := true
	allPassed := true
	checkpoints := make([]CheckpointResult, 0, len(task.Checkpoints))
	for _, cp := range task.Checkpoints {
		if math.IsNaN(cp.Weight) || math.IsInf(cp.Weight, 0) || cp.Weight <= 0 {
			return TaskScore{}, fmt.Errorf("benchmark: task %q checkpoint %q: weight must be a positive finite number", task.ID, cp.ID)
		}
		id := strings.TrimSpace(cp.ID)
		passed := verdicts[id]
		checkpoints = append(checkpoints, CheckpointResult{ID: id, Passed: passed})
		total += cp.Weight
		if passed {
			earned += cp.Weight
		} else {
			allPassed = false
			if cp.Required {
				requiredAllPassed = false
			}
		}
		if cp.Required {
			requiredSeen = true
		}
	}
	if total <= 0 {
		return TaskScore{}, fmt.Errorf("benchmark: task %q has no positive checkpoint weight", task.ID)
	}
	passed := allPassed
	if requiredSeen {
		passed = requiredAllPassed
	}
	return TaskScore{
		Checkpoints:  checkpoints,
		EarnedWeight: earned,
		TotalWeight:  total,
		Score:        earned / total,
		Passed:       passed,
	}, nil
}
