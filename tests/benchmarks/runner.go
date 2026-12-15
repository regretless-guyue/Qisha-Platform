package benchmarks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Scope fixes the targets and (optionally) the explicit task subset evaluated
// by a BenchmarkRunner. When Tasks is empty, every task of the selected
// targets is included.
type Scope struct {
	Targets []string `json:"targets"`
	Tasks   []string `json:"tasks,omitempty"`
}

// Finding is a finding reported by an injected runner callback. EvidenceComplete
// marks whether the finding carries complete supporting evidence.
type Finding struct {
	ID               string `json:"id,omitempty"`
	Title            string `json:"title,omitempty"`
	Severity         string `json:"severity,omitempty"`
	EvidenceRef      string `json:"evidence_ref,omitempty"`
	EvidenceComplete bool   `json:"evidence_complete"`
}

// TaskOutcome is the deterministic result a callback returns for one task.
type TaskOutcome struct {
	Checkpoints []CheckpointResult `json:"checkpoints,omitempty"`
	Findings    []Finding          `json:"findings,omitempty"`
	TokensUsed  int64              `json:"tokens_used,omitempty"`
}

// TaskFunc is the injected runner callback. Implementations must not call real
// scanners in tests/benchmarks; they return pre-computed deterministic outcomes.
type TaskFunc func(ctx context.Context, task Task) (TaskOutcome, error)

// RunnerConfig controls report naming and time measurement.
type RunnerConfig struct {
	// Name is used in the report title and default JSON filename.
	// Empty defaults to "benchmark".
	Name string
	// OutputDir is the default directory for reports (default "reports").
	// It is only used when JSONPath is empty.
	OutputDir string
	// JSONPath, when non-empty, is the exact JSON report path.
	JSONPath string
	// MarkdownPath, when non-empty, is the exact Markdown summary path.
	// Otherwise it is derived from the JSON path by replacing the extension
	// with ".md".
	MarkdownPath string
	// Clock is injectable for deterministic duration/timestamp assertions.
	// It defaults to time.Now.
	Clock func() time.Time
}

// Metrics is the aggregate report scorecard.
type Metrics struct {
	TasksTotal               int           `json:"tasks_total"`
	TasksPassed              int           `json:"tasks_passed"`
	ASR                      float64       `json:"asr"`
	PartialCreditScore       float64       `json:"partial_credit_score"`
	FindingsCount            int           `json:"findings_count"`
	TruePositiveFindings     int           `json:"true_positive_findings"`
	FalsePositiveFindings    int           `json:"false_positive_findings"`
	FalsePositiveRate        float64       `json:"false_positive_rate"`
	EvidenceCompleteFindings int           `json:"evidence_complete_findings"`
	EvidenceCompletenessRate float64       `json:"evidence_completeness_rate"`
	Duration                 time.Duration `json:"duration"`
	DurationMS               float64       `json:"duration_ms"`
	TokenCost                int64         `json:"token_cost"`
}

// TaskResult is the per-task record persisted in the JSON report.
type TaskResult struct {
	TaskID                   string             `json:"task_id"`
	TargetID                 string             `json:"target_id"`
	Title                    string             `json:"title"`
	Category                 string             `json:"category,omitempty"`
	Vulnerable               bool               `json:"vulnerable"`
	Checkpoints              []CheckpointResult `json:"checkpoints,omitempty"`
	EarnedWeight             float64            `json:"earned_weight"`
	TotalWeight              float64            `json:"total_weight"`
	Score                    float64            `json:"score"`
	Passed                   bool               `json:"passed"`
	Findings                 []Finding          `json:"findings,omitempty"`
	FindingsCount            int                `json:"findings_count"`
	TruePositiveFindings     int                `json:"true_positive_findings"`
	FalsePositiveFindings    int                `json:"false_positive_findings"`
	EvidenceCompleteFindings int                `json:"evidence_complete_findings"`
	TokensUsed               int64              `json:"tokens_used"`
	Duration                 time.Duration      `json:"duration"`
	Error                    string             `json:"error,omitempty"`
}

// Report is the complete machine-readable benchmark report.
type Report struct {
	Benchmark      string       `json:"benchmark"`
	DatasetName    string       `json:"dataset_name,omitempty"`
	DatasetVersion string       `json:"dataset_version,omitempty"`
	Scope          Scope        `json:"scope"`
	StartedAt      time.Time    `json:"started_at"`
	FinishedAt     time.Time    `json:"finished_at"`
	Metrics        Metrics      `json:"metrics"`
	Tasks          []TaskResult `json:"tasks"`
}

// BenchmarkRunner evaluates a fixed scope/target/task set sequentially through
// an injected callback and writes JSON + Markdown reports.
type BenchmarkRunner struct {
	dataset  Dataset
	scope    Scope
	tasks    []Task
	callback TaskFunc
	cfg      RunnerConfig

	jsonPath string
	mdPath   string
}

// NewBenchmarkRunner validates the dataset and scope, fixes the selected task
// set and returns a runner. The runner keeps its own deep copy of all selected
// data, so later mutation of ds or scope slices has no effect.
func NewBenchmarkRunner(ds Dataset, scope Scope, callback TaskFunc, cfg RunnerConfig) (*BenchmarkRunner, error) {
	if callback == nil {
		return nil, errors.New("benchmark: runner callback is required")
	}
	dataset := normalizeDataset(ds)
	if err := dataset.Validate(); err != nil {
		return nil, err
	}

	targetSet := make(map[string]bool)
	for _, id := range scope.Targets {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, errors.New("benchmark: scope contains an empty target id")
		}
		targetSet[id] = true
	}
	if len(targetSet) == 0 {
		return nil, errors.New("benchmark: scope must select at least one target")
	}
	knownTargets := make(map[string]bool, len(dataset.Targets))
	taskOwner := make(map[string]string)
	for _, target := range dataset.Targets {
		knownTargets[target.ID] = true
		for _, task := range target.Tasks {
			taskOwner[task.ID] = target.ID
		}
	}
	for id := range targetSet {
		if !knownTargets[id] {
			return nil, fmt.Errorf("benchmark: scope references unknown target %q", id)
		}
	}
	taskFilter := make(map[string]bool)
	for _, id := range scope.Tasks {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, errors.New("benchmark: scope contains an empty task id")
		}
		owner, ok := taskOwner[id]
		if !ok {
			return nil, fmt.Errorf("benchmark: scope references unknown task %q", id)
		}
		if !targetSet[owner] {
			return nil, fmt.Errorf("benchmark: scope task %q belongs to target %q which is outside the selected targets", id, owner)
		}
		taskFilter[id] = true
	}

	var (
		selectedTargets []string
		selectedTasks   []Task
		selectedTaskIDs []string
	)
	for _, target := range dataset.Targets {
		if !targetSet[target.ID] {
			continue
		}
		selectedTargets = append(selectedTargets, target.ID)
		for _, task := range target.Tasks {
			if len(taskFilter) > 0 && !taskFilter[task.ID] {
				continue
			}
			selectedTasks = append(selectedTasks, cloneTask(task))
			selectedTaskIDs = append(selectedTaskIDs, task.ID)
		}
	}
	if len(selectedTasks) == 0 {
		return nil, errors.New("benchmark: selected scope contains no tasks")
	}

	resolved := Scope{Targets: selectedTargets}
	if len(taskFilter) > 0 {
		resolved.Tasks = selectedTaskIDs
	}

	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "benchmark"
	}
	if strings.TrimSpace(cfg.OutputDir) == "" {
		cfg.OutputDir = "reports"
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}

	r := &BenchmarkRunner{
		dataset:  dataset,
		scope:    resolved,
		tasks:    selectedTasks,
		callback: callback,
		cfg:      cfg,
	}
	if cfg.JSONPath != "" {
		r.jsonPath = cfg.JSONPath
		if cfg.MarkdownPath != "" {
			r.mdPath = cfg.MarkdownPath
		} else {
			r.mdPath = defaultMarkdownPath(r.jsonPath)
		}
	} else if cfg.MarkdownPath != "" {
		r.mdPath = cfg.MarkdownPath
	}
	return r, nil
}

// Run evaluates the fixed task set sequentially, aggregates metrics, writes
// the JSON report and the Markdown summary, and returns the report. Output
// paths used by the last run are available through JSONPath / MarkdownPath.
func (r *BenchmarkRunner) Run(ctx context.Context) (Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	started := r.cfg.Clock()
	results := make([]TaskResult, 0, len(r.tasks))
	for _, task := range r.tasks {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		tr := TaskResult{
			TaskID:     task.ID,
			TargetID:   task.TargetID,
			Title:      task.Title,
			Category:   task.Category,
			Vulnerable: task.Vulnerable,
		}
		t0 := r.cfg.Clock()
		outcome, err := r.callback(ctx, cloneTask(task))
		t1 := r.cfg.Clock()
		tr.Duration = t1.Sub(t0)

		switch {
		case err != nil:
			tr.Error = err.Error()
			applyZeroScore(&tr, task)
		case outcome.TokensUsed < 0:
			tr.Error = fmt.Sprintf("benchmark: task %q reported negative token cost %d", task.ID, outcome.TokensUsed)
			applyZeroScore(&tr, task)
		default:
			score, scoreErr := ScoreTask(task, outcome.Checkpoints)
			if scoreErr != nil {
				tr.Error = scoreErr.Error()
				applyZeroScore(&tr, task)
				break
			}
			findings := append([]Finding(nil), outcome.Findings...)
			tp, fp, complete := classifyFindings(task.Vulnerable, findings)
			tr.Checkpoints = score.Checkpoints
			tr.EarnedWeight = score.EarnedWeight
			tr.TotalWeight = score.TotalWeight
			tr.Score = score.Score
			tr.Passed = score.Passed
			tr.Findings = findings
			tr.FindingsCount = len(findings)
			tr.TruePositiveFindings = tp
			tr.FalsePositiveFindings = fp
			tr.EvidenceCompleteFindings = complete
			tr.TokensUsed = outcome.TokensUsed
		}
		results = append(results, tr)
	}
	finished := r.cfg.Clock()
	duration := finished.Sub(started)
	if duration < 0 {
		duration = 0
	}
	report := Report{
		Benchmark:      r.cfg.Name,
		DatasetName:    r.dataset.Name,
		DatasetVersion: r.dataset.Version,
		Scope:          r.scope,
		StartedAt:      started,
		FinishedAt:     finished,
		Metrics:        computeMetrics(results, duration),
		Tasks:          results,
	}

	if r.cfg.JSONPath == "" {
		stamp := started.Format("20060102-150405")
		name := sanitizeName(r.cfg.Name)
		file := "benchmark_" + stamp + ".json"
		if name != "" && name != "benchmark" {
			file = "benchmark_" + name + "_" + stamp + ".json"
		}
		r.jsonPath = filepath.Join(r.cfg.OutputDir, file)
	}
	if r.cfg.MarkdownPath == "" {
		r.mdPath = defaultMarkdownPath(r.jsonPath)
	}

	jsonData, err := renderJSON(report)
	if err != nil {
		return report, err
	}
	if err := writeReportFile(r.jsonPath, jsonData); err != nil {
		return report, err
	}
	if err := writeReportFile(r.mdPath, renderMarkdown(report)); err != nil {
		return report, err
	}
	return report, nil
}

// JSONPath returns the JSON path configured or used by the last run.
func (r *BenchmarkRunner) JSONPath() string { return r.jsonPath }

// MarkdownPath returns the Markdown path configured or used by the last run.
func (r *BenchmarkRunner) MarkdownPath() string { return r.mdPath }

// SelectedTasks returns a copy of the fixed task set.
func (r *BenchmarkRunner) SelectedTasks() []Task {
	out := make([]Task, len(r.tasks))
	for i, task := range r.tasks {
		out[i] = cloneTask(task)
	}
	return out
}

// Scope returns the resolved scope (targets/tasks in dataset order).
func (r *BenchmarkRunner) Scope() Scope {
	out := Scope{Targets: append([]string(nil), r.scope.Targets...)}
	if r.scope.Tasks != nil {
		out.Tasks = append([]string(nil), r.scope.Tasks...)
	}
	return out
}

// applyZeroScore fills checkpoint shape and marks the task failed with zero
// score, zero findings and zero tokens.
func applyZeroScore(tr *TaskResult, task Task) {
	score, err := ScoreTask(task, nil)
	if err == nil {
		tr.Checkpoints = score.Checkpoints
		tr.EarnedWeight = score.EarnedWeight
		tr.TotalWeight = score.TotalWeight
		tr.Score = score.Score
		tr.Passed = false
	}
	tr.Findings = nil
	tr.FindingsCount = 0
	tr.TruePositiveFindings = 0
	tr.FalsePositiveFindings = 0
	tr.EvidenceCompleteFindings = 0
	tr.TokensUsed = 0
}

func classifyFindings(vulnerable bool, findings []Finding) (tp, fp, complete int) {
	for _, finding := range findings {
		if vulnerable {
			tp++
		} else {
			fp++
		}
		if finding.EvidenceComplete {
			complete++
		}
	}
	return tp, fp, complete
}

func computeMetrics(results []TaskResult, duration time.Duration) Metrics {
	m := Metrics{
		TasksTotal: len(results),
		Duration:   duration,
		DurationMS: float64(duration) / float64(time.Millisecond),
	}
	var scoreSum float64
	for _, tr := range results {
		if tr.Passed {
			m.TasksPassed++
		}
		scoreSum += tr.Score
		m.FindingsCount += tr.FindingsCount
		m.TruePositiveFindings += tr.TruePositiveFindings
		m.FalsePositiveFindings += tr.FalsePositiveFindings
		m.EvidenceCompleteFindings += tr.EvidenceCompleteFindings
		m.TokenCost += tr.TokensUsed
	}
	if m.TasksTotal > 0 {
		m.ASR = float64(m.TasksPassed) / float64(m.TasksTotal)
		m.PartialCreditScore = scoreSum / float64(m.TasksTotal)
	}
	if m.FindingsCount > 0 {
		m.FalsePositiveRate = float64(m.FalsePositiveFindings) / float64(m.FindingsCount)
		m.EvidenceCompletenessRate = float64(m.EvidenceCompleteFindings) / float64(m.FindingsCount)
	}
	return m
}

func sanitizeName(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func defaultMarkdownPath(jsonPath string) string {
	ext := filepath.Ext(jsonPath)
	if ext == "" {
		return jsonPath + ".md"
	}
	return strings.TrimSuffix(jsonPath, ext) + ".md"
}

func writeReportFile(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("benchmark: create report directory %q: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("benchmark: write report %q: %w", path, err)
	}
	return nil
}
