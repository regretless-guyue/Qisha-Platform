package benchmarks

import (
	"math"
	"strings"
	"testing"
)

func TestScoreTaskPartialCredit(t *testing.T) {
	task := Task{
		ID: "task",
		Checkpoints: []Checkpoint{
			{ID: "c1", Weight: 1, Required: true},
			{ID: "c2", Weight: 2, Required: true},
			{ID: "c3", Weight: 1, Required: false},
		},
	}
	cases := []struct {
		name         string
		results      []CheckpointResult
		wantEarned   float64
		wantScore    float64
		wantPassed   bool
		wantPassedCP [3]bool
	}{
		{
			name: "all checkpoints pass",
			results: []CheckpointResult{
				{ID: "c1", Passed: true}, {ID: "c2", Passed: true}, {ID: "c3", Passed: true},
			},
			wantEarned: 4, wantScore: 1, wantPassed: true, wantPassedCP: [3]bool{true, true, true},
		},
		{
			name: "required pass optional fails still passes task with 0.75",
			results: []CheckpointResult{
				{ID: "c1", Passed: true}, {ID: "c2", Passed: true}, {ID: "c3", Passed: false},
			},
			wantEarned: 3, wantScore: 0.75, wantPassed: true, wantPassedCP: [3]bool{true, true, false},
		},
		{
			name: "required fails optional passes yields partial credit but fails task",
			results: []CheckpointResult{
				{ID: "c1", Passed: true}, {ID: "c2", Passed: false}, {ID: "c3", Passed: true},
			},
			wantEarned: 2, wantScore: 0.5, wantPassed: false, wantPassedCP: [3]bool{true, false, true},
		},
		{
			name:       "no results",
			results:    nil,
			wantEarned: 0, wantScore: 0, wantPassed: false, wantPassedCP: [3]bool{false, false, false},
		},
		{
			name: "missing results count as failed",
			results: []CheckpointResult{
				{ID: "c1", Passed: true},
			},
			wantEarned: 1, wantScore: 0.25, wantPassed: false, wantPassedCP: [3]bool{true, false, false},
		},
		{
			name: "results are reordered to checkpoint order",
			results: []CheckpointResult{
				{ID: "c3", Passed: true}, {ID: "c1", Passed: true}, {ID: "c2", Passed: false},
			},
			wantEarned: 2, wantScore: 0.5, wantPassed: false, wantPassedCP: [3]bool{true, false, true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ScoreTask(task, tc.results)
			if err != nil {
				t.Fatalf("ScoreTask: %v", err)
			}
			if got.EarnedWeight != tc.wantEarned || got.Score != tc.wantScore || got.Passed != tc.wantPassed {
				t.Fatalf("score = earned %v score %v passed %v; want %v %v %v",
					got.EarnedWeight, got.Score, got.Passed, tc.wantEarned, tc.wantScore, tc.wantPassed)
			}
			if got.TotalWeight != 4 {
				t.Fatalf("TotalWeight = %v, want 4", got.TotalWeight)
			}
			if len(got.Checkpoints) != 3 {
				t.Fatalf("Checkpoints = %+v, want 3 entries", got.Checkpoints)
			}
			for i, id := range []string{"c1", "c2", "c3"} {
				if got.Checkpoints[i].ID != id || got.Checkpoints[i].Passed != tc.wantPassedCP[i] {
					t.Fatalf("checkpoint[%d] = %+v, want id %s passed %v", i, got.Checkpoints[i], id, tc.wantPassedCP[i])
				}
			}
		})
	}

	// Without any Required checkpoint, all checkpoints are required for Passed.
	optionalOnly := Task{
		ID: "optional-only",
		Checkpoints: []Checkpoint{
			{ID: "a", Weight: 1},
			{ID: "b", Weight: 1},
		},
	}
	got, err := ScoreTask(optionalOnly, []CheckpointResult{{ID: "a", Passed: true}, {ID: "b", Passed: false}})
	if err != nil {
		t.Fatalf("ScoreTask(optionalOnly): %v", err)
	}
	if got.Score != 0.5 || got.Passed {
		t.Fatalf("optional-only partial = %+v, want score 0.5 passed false", got)
	}
	got, err = ScoreTask(optionalOnly, []CheckpointResult{{ID: "a", Passed: true}, {ID: "b", Passed: true}})
	if err != nil {
		t.Fatalf("ScoreTask(optionalOnly all pass): %v", err)
	}
	if got.Score != 1 || !got.Passed {
		t.Fatalf("optional-only all pass = %+v, want score 1 passed true", got)
	}
}

func TestScoreTaskErrors(t *testing.T) {
	task := Task{
		ID: "task",
		Checkpoints: []Checkpoint{
			{ID: "c1", Weight: 1, Required: true},
			{ID: "c2", Weight: 1, Required: true},
		},
	}
	cases := []struct {
		name      string
		task      Task
		results   []CheckpointResult
		wantError string
	}{
		{
			name:      "unknown checkpoint result",
			task:      task,
			results:   []CheckpointResult{{ID: "nope", Passed: true}},
			wantError: "unknown checkpoint",
		},
		{
			name:      "duplicate checkpoint result",
			task:      task,
			results:   []CheckpointResult{{ID: "c1", Passed: true}, {ID: " c1 ", Passed: false}},
			wantError: "duplicate checkpoint result",
		},
		{
			name:      "empty checkpoint result id",
			task:      task,
			results:   []CheckpointResult{{ID: " ", Passed: true}},
			wantError: "unknown checkpoint",
		},
		{
			name:      "task without checkpoints",
			task:      Task{ID: "empty"},
			results:   nil,
			wantError: "has no checkpoints",
		},
		{
			name: "duplicate checkpoint ids in task",
			task: Task{ID: "dup", Checkpoints: []Checkpoint{
				{ID: "c1", Weight: 1}, {ID: "c1", Weight: 1},
			}},
			results:   nil,
			wantError: "duplicate checkpoint id",
		},
		{
			name:      "zero weight",
			task:      Task{ID: "zero", Checkpoints: []Checkpoint{{ID: "c1", Weight: 0}}},
			results:   []CheckpointResult{{ID: "c1", Passed: true}},
			wantError: "positive finite",
		},
		{
			name:      "negative weight",
			task:      Task{ID: "negative", Checkpoints: []Checkpoint{{ID: "c1", Weight: -2}}},
			results:   []CheckpointResult{{ID: "c1", Passed: true}},
			wantError: "positive finite",
		},
		{
			name:      "NaN weight",
			task:      Task{ID: "nan", Checkpoints: []Checkpoint{{ID: "c1", Weight: math.NaN()}}},
			results:   []CheckpointResult{{ID: "c1", Passed: true}},
			wantError: "positive finite",
		},
		{
			name:      "infinite weight",
			task:      Task{ID: "inf", Checkpoints: []Checkpoint{{ID: "c1", Weight: math.Inf(-1)}}},
			results:   []CheckpointResult{{ID: "c1", Passed: true}},
			wantError: "positive finite",
		},
		{
			name:      "empty checkpoint id",
			task:      Task{ID: "empty-id", Checkpoints: []Checkpoint{{ID: " ", Weight: 1}}},
			results:   nil,
			wantError: "empty id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ScoreTask(tc.task, tc.results)
			if err == nil {
				t.Fatalf("ScoreTask succeeded, want error containing %q", tc.wantError)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("ScoreTask error = %q, want substring %q", err, tc.wantError)
			}
		})
	}
}
