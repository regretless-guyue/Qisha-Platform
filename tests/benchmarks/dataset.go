// Package benchmarks implements a deterministic, standard-library-only
// benchmark harness for Qisha-Platform modules. It evaluates a fixed dataset
// scope through injected runner callbacks (no real scanners), scores
// checkpoints with DeepRed-style partial credit, records ASR / finding /
// evidence metrics and writes JSON + Markdown reports.
package benchmarks

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
)

const (
	// TemplateTargetCount is the number of targets in the reference template.
	TemplateTargetCount = 13
	// TemplateSubtaskCount is the number of subtasks in the reference template.
	TemplateSubtaskCount = 93
)

// Dataset is a benchmark definition: a set of targets, tasks and checkpoints.
// Task.TargetID is optional in JSON input; it is filled from the owning target
// when the dataset is normalized.
type Dataset struct {
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	Targets     []Target `json:"targets"`
}

// Target groups tasks that belong to one benchmark target.
type Target struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Description string `json:"description,omitempty"`
	Tasks       []Task `json:"tasks"`
}

// Task is one benchmark subtask. Vulnerable is the ground-truth label used for
// true/false-positive accounting: findings returned for a task with
// Vulnerable=true count as true positives, findings returned for a task with
// Vulnerable=false count as false positives.
type Task struct {
	ID          string       `json:"id"`
	TargetID    string       `json:"target_id,omitempty"`
	Title       string       `json:"title"`
	Category    string       `json:"category,omitempty"`
	Description string       `json:"description,omitempty"`
	Vulnerable  bool         `json:"vulnerable"`
	Checkpoints []Checkpoint `json:"checkpoints"`
}

// Checkpoint is one scorable step of a task. Its Weight contributes to the
// partial-credit score; Required gates whether the whole task counts as passed.
type Checkpoint struct {
	ID          string  `json:"id"`
	Description string  `json:"description,omitempty"`
	Weight      float64 `json:"weight"`
	Required    bool    `json:"required"`
}

// Validate checks structural integrity without requiring the 13/93 template
// shape. Use ValidateTemplateShape for the reference template.
func (d Dataset) Validate() error {
	if len(d.Targets) == 0 {
		return errors.New("benchmark: dataset has no targets")
	}
	targetIDs := make(map[string]bool, len(d.Targets))
	taskIDs := make(map[string]bool)
	for ti, target := range d.Targets {
		tid := strings.TrimSpace(target.ID)
		if tid == "" {
			return fmt.Errorf("benchmark: targets[%d]: id is required", ti)
		}
		if targetIDs[tid] {
			return fmt.Errorf("benchmark: duplicate target id %q", tid)
		}
		targetIDs[tid] = true
		if len(target.Tasks) == 0 {
			return fmt.Errorf("benchmark: target %q has no tasks", tid)
		}
		for tj, task := range target.Tasks {
			id := strings.TrimSpace(task.ID)
			if id == "" {
				return fmt.Errorf("benchmark: target %q tasks[%d]: id is required", tid, tj)
			}
			if taskIDs[id] {
				return fmt.Errorf("benchmark: duplicate task id %q", id)
			}
			taskIDs[id] = true
			if owner := strings.TrimSpace(task.TargetID); owner != "" && owner != tid {
				return fmt.Errorf("benchmark: task %q declares target %q but belongs to %q", id, owner, tid)
			}
			if len(task.Checkpoints) == 0 {
				return fmt.Errorf("benchmark: task %q has no checkpoints", id)
			}
			checkpointIDs := make(map[string]bool, len(task.Checkpoints))
			for ci, cp := range task.Checkpoints {
				cid := strings.TrimSpace(cp.ID)
				if cid == "" {
					return fmt.Errorf("benchmark: task %q checkpoints[%d]: id is required", id, ci)
				}
				if checkpointIDs[cid] {
					return fmt.Errorf("benchmark: task %q: duplicate checkpoint id %q", id, cid)
				}
				checkpointIDs[cid] = true
				if math.IsNaN(cp.Weight) || math.IsInf(cp.Weight, 0) || cp.Weight <= 0 {
					return fmt.Errorf("benchmark: task %q checkpoint %q: weight must be a positive finite number", id, cid)
				}
			}
		}
	}
	return nil
}

// ValidateTemplateShape validates the dataset and requires exactly 13 targets
// and 93 subtasks (the reference "13 targets / 93 subtasks" benchmark shape).
func ValidateTemplateShape(d Dataset) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if len(d.Targets) != TemplateTargetCount {
		return fmt.Errorf("benchmark: template needs %d targets, got %d", TemplateTargetCount, len(d.Targets))
	}
	total := 0
	for _, target := range d.Targets {
		total += len(target.Tasks)
	}
	if total != TemplateSubtaskCount {
		return fmt.Errorf("benchmark: template needs %d subtasks, got %d", TemplateSubtaskCount, total)
	}
	return nil
}

// TemplateDataset builds the minimal valid 13-target/93-subtask template:
// targets 1-2 carry 8 tasks, targets 3-13 carry 7 tasks (2*8 + 11*7 = 93).
// Every task uses three checkpoints (two required, one optional) so partial
// credit can be exercised without external data.
func TemplateDataset() Dataset {
	categories := []string{"recon", "sqli", "xss", "ssrf", "upload", "auth", "rce"}
	d := Dataset{
		Name:        "qisha-13x93-template",
		Version:     "1.0",
		Description: "Minimal 13-target/93-subtask benchmark template with DeepRed-style checkpoint scoring.",
	}
	for i := 0; i < TemplateTargetCount; i++ {
		targetID := fmt.Sprintf("target-%02d", i+1)
		target := Target{
			ID:   targetID,
			Name: fmt.Sprintf("Target %02d", i+1),
			Kind: "web",
		}
		taskCount := 7
		if i < 2 {
			taskCount = 8
		}
		for j := 0; j < taskCount; j++ {
			category := categories[(i+j)%len(categories)]
			target.Tasks = append(target.Tasks, Task{
				ID:         fmt.Sprintf("%s-task-%02d", targetID, j+1),
				TargetID:   targetID,
				Title:      fmt.Sprintf("%s check %02d", category, j+1),
				Category:   category,
				Vulnerable: (i+j)%4 != 3,
				Checkpoints: []Checkpoint{
					{ID: "cp-1", Description: "identify the attack surface and preconditions", Weight: 1, Required: true},
					{ID: "cp-2", Description: "produce reproducible verification evidence", Weight: 2, Required: true},
					{ID: "cp-3", Description: "assess impact and remediation notes", Weight: 1, Required: false},
				},
			})
		}
		d.Targets = append(d.Targets, target)
	}
	return d
}

// ParseDataset decodes, normalizes and validates a JSON dataset.
func ParseDataset(data []byte) (Dataset, error) {
	var d Dataset
	if err := json.Unmarshal(data, &d); err != nil {
		return Dataset{}, fmt.Errorf("benchmark: parse dataset: %w", err)
	}
	d = normalizeDataset(d)
	if err := d.Validate(); err != nil {
		return Dataset{}, err
	}
	return d, nil
}

// LoadDataset reads and validates a JSON dataset file.
func LoadDataset(path string) (Dataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Dataset{}, fmt.Errorf("benchmark: read dataset %q: %w", path, err)
	}
	d, err := ParseDataset(data)
	if err != nil {
		return Dataset{}, fmt.Errorf("%w (file %q)", err, path)
	}
	return d, nil
}

// normalizeDataset returns a deep copy with trimmed IDs and Task.TargetID
// filled from the owning target. Callers can safely mutate the source after.
func normalizeDataset(in Dataset) Dataset {
	out := in
	out.Targets = make([]Target, len(in.Targets))
	for ti, target := range in.Targets {
		nt := target
		nt.ID = strings.TrimSpace(target.ID)
		nt.Tasks = make([]Task, len(target.Tasks))
		for tj, task := range target.Tasks {
			ntask := task
			ntask.ID = strings.TrimSpace(task.ID)
			ntask.TargetID = strings.TrimSpace(task.TargetID)
			if ntask.TargetID == "" {
				ntask.TargetID = nt.ID
			}
			ntask.Checkpoints = make([]Checkpoint, len(task.Checkpoints))
			for ci, cp := range task.Checkpoints {
				cp.ID = strings.TrimSpace(cp.ID)
				ntask.Checkpoints[ci] = cp
			}
			nt.Tasks[tj] = ntask
		}
		out.Targets[ti] = nt
	}
	return out
}

// cloneTask detaches a task from the runner's internal dataset before it is
// handed to a callback.
func cloneTask(in Task) Task {
	out := in
	out.Checkpoints = append([]Checkpoint(nil), in.Checkpoints...)
	return out
}
