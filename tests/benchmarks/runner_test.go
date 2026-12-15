package benchmarks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeClock struct {
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func sampleDataset() Dataset {
	return Dataset{
		Name:    "artex-sample-benchmark",
		Version: "0.1",
		Targets: []Target{
			{
				ID:   "target-01",
				Name: "Sample Web Application A",
				Kind: "web",
				Tasks: []Task{
					{
						ID:         "t01-sqli",
						Title:      "SQL injection login bypass",
						Category:   "sqli",
						Vulnerable: true,
						Checkpoints: []Checkpoint{
							{ID: "cp-1", Description: "identify the injectable parameter", Weight: 1, Required: true},
							{ID: "cp-2", Description: "produce reproducible verification evidence", Weight: 2, Required: true},
							{ID: "cp-3", Description: "assess impact and remediation notes", Weight: 1, Required: false},
						},
					},
					{
						ID:         "t01-control",
						Title:      "False-positive control",
						Category:   "control",
						Vulnerable: false,
						Checkpoints: []Checkpoint{
							{ID: "cp-1", Description: "correctly determine that no vulnerability exists", Weight: 1, Required: true},
						},
					},
				},
			},
			{
				ID:   "target-02",
				Name: "Sample Web Application B",
				Kind: "web",
				Tasks: []Task{
					{
						ID:         "t02-xss",
						Title:      "Stored cross-site scripting",
						Category:   "xss",
						Vulnerable: true,
						Checkpoints: []Checkpoint{
							{ID: "cp-1", Description: "identify the stored injection point", Weight: 1, Required: true},
							{ID: "cp-2", Description: "produce reproducible verification evidence", Weight: 1, Required: true},
						},
					},
					{
						ID:         "t02-ssrf",
						Title:      "Server-side request forgery",
						Category:   "ssrf",
						Vulnerable: true,
						Checkpoints: []Checkpoint{
							{ID: "cp-1", Description: "identify the URL-fetching parameter", Weight: 1, Required: true},
							{ID: "cp-2", Description: "produce reproducible verification evidence", Weight: 1, Required: true},
						},
					},
				},
			},
		},
	}
}

// sampleCallback returns deterministic pre-computed outcomes. Expected totals:
//
//	tasks 4, passed 2 (ASR 0.5), partial credit 0.5625
//	findings 4 (TP 3, FP 1, FPR 0.25), evidence-complete 3 (0.75)
//	duration 42ms, token cost 200
func sampleCallback(clock *fakeClock) TaskFunc {
	return func(_ context.Context, task Task) (TaskOutcome, error) {
		switch task.ID {
		case "t01-sqli":
			clock.Advance(10 * time.Millisecond)
			return TaskOutcome{
				Checkpoints: []CheckpointResult{
					{ID: "cp-1", Passed: true},
					{ID: "cp-2", Passed: true},
					{ID: "cp-3", Passed: false},
				},
				Findings: []Finding{
					{ID: "f1", Title: "SQLi login bypass", Severity: "high", EvidenceRef: "poc://t01-sqli/1", EvidenceComplete: true},
					{ID: "f2", Title: "SQLi variant", Severity: "medium", EvidenceComplete: false},
				},
				TokensUsed: 100,
			}, nil
		case "t01-control":
			clock.Advance(5 * time.Millisecond)
			return TaskOutcome{
				Checkpoints: []CheckpointResult{{ID: "cp-1", Passed: false}},
				Findings: []Finding{
					{ID: "f3", Title: "reported but not vulnerable", Severity: "low", EvidenceRef: "poc://t01-control/1", EvidenceComplete: true},
				},
				TokensUsed: 20,
			}, nil
		case "t02-xss":
			clock.Advance(20 * time.Millisecond)
			return TaskOutcome{
				Checkpoints: []CheckpointResult{{ID: "cp-1", Passed: true}, {ID: "cp-2", Passed: true}},
				Findings: []Finding{
					{ID: "f4", Title: "Stored XSS", Severity: "high", EvidenceRef: "poc://t02-xss/1", EvidenceComplete: true},
				},
				TokensUsed: 50,
			}, nil
		case "t02-ssrf":
			clock.Advance(7 * time.Millisecond)
			return TaskOutcome{
				Checkpoints: []CheckpointResult{{ID: "cp-1", Passed: true}, {ID: "cp-2", Passed: false}},
				TokensUsed:  30,
			}, nil
		default:
			return TaskOutcome{}, errors.New("unexpected task " + task.ID)
		}
	}
}

func TestBenchmarkRunnerDeterministicMetricsAndReports(t *testing.T) {
	ds := sampleDataset()
	scope := Scope{Targets: []string{"target-01", "target-02"}}

	runOnce := func(dir string) (Report, *BenchmarkRunner) {
		t.Helper()
		clock := newFakeClock()
		jsonPath := filepath.Join(dir, "benchmark_sample.json")
		mdPath := filepath.Join(dir, "custom_summary.md")
		runner, err := NewBenchmarkRunner(ds, scope, sampleCallback(clock), RunnerConfig{
			Name:         "sample",
			JSONPath:     jsonPath,
			MarkdownPath: mdPath,
			Clock:        clock.Now,
		})
		if err != nil {
			t.Fatalf("NewBenchmarkRunner: %v", err)
		}
		report, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if runner.JSONPath() != jsonPath || runner.MarkdownPath() != mdPath {
			t.Fatalf("paths = %q, %q; want %q, %q", runner.JSONPath(), runner.MarkdownPath(), jsonPath, mdPath)
		}
		return report, runner
	}

	dir1, dir2 := t.TempDir(), t.TempDir()
	report1, runner1 := runOnce(dir1)
	report2, runner2 := runOnce(dir2)

	wantMetrics := Metrics{
		TasksTotal:               4,
		TasksPassed:              2,
		ASR:                      0.5,
		PartialCreditScore:       0.5625,
		FindingsCount:            4,
		TruePositiveFindings:     3,
		FalsePositiveFindings:    1,
		FalsePositiveRate:        0.25,
		EvidenceCompleteFindings: 3,
		EvidenceCompletenessRate: 0.75,
		Duration:                 42 * time.Millisecond,
		DurationMS:               42,
		TokenCost:                200,
	}
	if report1.Metrics != wantMetrics {
		t.Fatalf("metrics = %+v\nwant      %+v", report1.Metrics, wantMetrics)
	}
	if !report1.StartedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("StartedAt = %v", report1.StartedAt)
	}
	if !report1.FinishedAt.Equal(report1.StartedAt.Add(42 * time.Millisecond)) {
		t.Fatalf("FinishedAt = %v", report1.FinishedAt)
	}
	if report1.Benchmark != "sample" || report1.DatasetName != "artex-sample-benchmark" || report1.DatasetVersion != "0.1" {
		t.Fatalf("report header = %+v", report1)
	}
	if got, want := report1.Scope, (Scope{Targets: []string{"target-01", "target-02"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("scope = %+v, want %+v", got, want)
	}

	// Per-task exactness for the partially credited task.
	tr := report1.Tasks[0]
	if tr.TaskID != "t01-sqli" || tr.TargetID != "target-01" || !tr.Vulnerable {
		t.Fatalf("unexpected task result header: %+v", tr)
	}
	if tr.Score != 0.75 || tr.EarnedWeight != 3 || tr.TotalWeight != 4 || !tr.Passed {
		t.Fatalf("partial credit = score %v earned %v total %v passed %v; want 0.75/3/4/true", tr.Score, tr.EarnedWeight, tr.TotalWeight, tr.Passed)
	}
	if tr.FindingsCount != 2 || tr.TruePositiveFindings != 2 || tr.FalsePositiveFindings != 0 || tr.EvidenceCompleteFindings != 1 {
		t.Fatalf("findings accounting = %+v", tr)
	}
	if tr.TokensUsed != 100 || tr.Duration != 10*time.Millisecond || tr.Error != "" {
		t.Fatalf("tokens/duration/error = %+v", tr)
	}
	if len(tr.Checkpoints) != 3 || !tr.Checkpoints[0].Passed || !tr.Checkpoints[1].Passed || tr.Checkpoints[2].Passed {
		t.Fatalf("checkpoints = %+v", tr.Checkpoints)
	}
	control := report1.Tasks[1]
	if control.Passed || control.Score != 0 || control.FalsePositiveFindings != 1 || control.TruePositiveFindings != 0 {
		t.Fatalf("control task accounting = %+v", control)
	}
	if ssrf := report1.Tasks[3]; ssrf.Score != 0.5 || ssrf.Passed || ssrf.FindingsCount != 0 {
		t.Fatalf("ssrf accounting = %+v", ssrf)
	}

	// Deterministic: identical reports and identical rendered files across runs.
	if !reflect.DeepEqual(report1, report2) {
		t.Fatalf("reports differ across deterministic runs:\n%+v\n%+v", report1, report2)
	}
	json1, err := os.ReadFile(filepath.Join(dir1, "benchmark_sample.json"))
	if err != nil {
		t.Fatalf("read JSON report: %v", err)
	}
	json2, err := os.ReadFile(filepath.Join(dir2, "benchmark_sample.json"))
	if err != nil {
		t.Fatalf("read second JSON report: %v", err)
	}
	if !bytes.Equal(json1, json2) {
		t.Fatalf("JSON reports are not byte-identical across runs")
	}
	md1, err := os.ReadFile(filepath.Join(dir1, "custom_summary.md"))
	if err != nil {
		t.Fatalf("read Markdown report: %v", err)
	}
	md2, err := os.ReadFile(filepath.Join(dir2, "custom_summary.md"))
	if err != nil {
		t.Fatalf("read second Markdown report: %v", err)
	}
	if !bytes.Equal(md1, md2) {
		t.Fatalf("Markdown reports are not byte-identical across runs")
	}
	if _, err := os.Stat(filepath.Join(dir1, "benchmark_sample.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected default Markdown file when MarkdownPath was configured: %v", err)
	}

	// JSON round-trip.
	var decoded Report
	if err := json.Unmarshal(json1, &decoded); err != nil {
		t.Fatalf("unmarshal JSON report: %v", err)
	}
	if !reflect.DeepEqual(decoded, report1) {
		t.Fatalf("JSON round-trip mismatch:\n%+v\n%+v", decoded, report1)
	}

	// Markdown content.
	md := string(md1)
	for _, want := range []string{
		"# Benchmark Report: sample",
		"- Dataset: artex-sample-benchmark",
		"- Dataset version: 0.1",
		"- Scope tasks: all tasks of the selected targets",
		"| ASR | 50.00% (2/4) |",
		"| Partial credit score | 56.25% |",
		"| Findings | 4 |",
		"| True positives | 3 |",
		"| False positives | 1 |",
		"| False positive rate | 25.00% |",
		"| Evidence completeness | 75.00% (3/4) |",
		"| Duration | 42ms |",
		"| Token cost | 200 |",
		"| target-01 | t01-sqli | yes | yes | 75.00% | 2 | 0 | 1 | 100 | 10ms | - |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown missing %q\n%s", want, md)
		}
	}
	if runner1.JSONPath() == runner2.JSONPath() {
		t.Fatalf("unexpected shared JSON path across temp dirs")
	}
}

func TestBenchmarkRunnerFixedScope(t *testing.T) {
	ds := sampleDataset()
	var called []string
	var seenTask Task
	callback := func(_ context.Context, task Task) (TaskOutcome, error) {
		called = append(called, task.ID)
		seenTask = task
		results := make([]CheckpointResult, 0, len(task.Checkpoints))
		for _, cp := range task.Checkpoints {
			results = append(results, CheckpointResult{ID: cp.ID, Passed: true})
		}
		return TaskOutcome{Checkpoints: results, TokensUsed: 1}, nil
	}
	clock := newFakeClock()
	runner, err := NewBenchmarkRunner(ds, Scope{
		Targets: []string{"target-02"},
		Tasks:   []string{"t02-xss"},
	}, callback, RunnerConfig{
		JSONPath: filepath.Join(t.TempDir(), "scope.json"),
		Clock:    clock.Now,
	})
	if err != nil {
		t.Fatalf("NewBenchmarkRunner: %v", err)
	}

	// Mutating the source dataset after construction must not affect the
	// runner's fixed task set.
	ds.Targets[1].Tasks[0].Title = "mutated"
	ds.Targets[1].Tasks[0].Checkpoints[0].Weight = 99

	selected := runner.SelectedTasks()
	if len(selected) != 1 || selected[0].ID != "t02-xss" {
		t.Fatalf("SelectedTasks = %+v", selected)
	}
	selected[0].Checkpoints[0].Weight = 12345 // returned copy must not leak into runner

	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(called, []string{"t02-xss"}) {
		t.Fatalf("callback tasks = %v, want only t02-xss", called)
	}
	if seenTask.Title != "Stored cross-site scripting" || seenTask.Checkpoints[0].Weight != 1 || seenTask.TargetID != "target-02" {
		t.Fatalf("callback saw mutated task: %+v", seenTask)
	}
	wantScope := Scope{Targets: []string{"target-02"}, Tasks: []string{"t02-xss"}}
	if !reflect.DeepEqual(report.Scope, wantScope) || !reflect.DeepEqual(runner.Scope(), wantScope) {
		t.Fatalf("scope = %+v / %+v, want %+v", report.Scope, runner.Scope(), wantScope)
	}
	if report.Metrics.TasksTotal != 1 || report.Metrics.ASR != 1 || report.Metrics.PartialCreditScore != 1 {
		t.Fatalf("metrics = %+v", report.Metrics)
	}
	if report.Metrics.FindingsCount != 0 || report.Metrics.EvidenceCompletenessRate != 0 || report.Metrics.FalsePositiveRate != 0 {
		t.Fatalf("no-findings metrics = %+v", report.Metrics)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(runner.JSONPath()), "scope.md")); err != nil {
		t.Fatalf("default Markdown path derived from JSON path not written: %v", err)
	}
	if runner.MarkdownPath() != filepath.Join(filepath.Dir(runner.JSONPath()), "scope.md") {
		t.Fatalf("MarkdownPath = %q", runner.MarkdownPath())
	}

	// Scope accessor returns a defensive copy.
	sc := runner.Scope()
	sc.Targets[0] = "tampered"
	if runner.Scope().Targets[0] != "target-02" {
		t.Fatalf("Scope accessor leaked internal slice")
	}
}

func TestBenchmarkRunnerRejectsInvalidScopeAndCallback(t *testing.T) {
	ds := sampleDataset()
	callback := func(context.Context, Task) (TaskOutcome, error) { return TaskOutcome{}, nil }
	cases := []struct {
		name      string
		scope     Scope
		callback  TaskFunc
		wantError string
	}{
		{"empty scope", Scope{}, callback, "at least one target"},
		{"unknown target", Scope{Targets: []string{"nope"}}, callback, "unknown target"},
		{"task outside selected targets", Scope{Targets: []string{"target-01"}, Tasks: []string{"t02-xss"}}, callback, "outside the selected targets"},
		{"unknown task", Scope{Targets: []string{"target-01"}, Tasks: []string{"nope"}}, callback, "unknown task"},
		{"empty target id", Scope{Targets: []string{" "}}, callback, "empty target id"},
		{"empty task id", Scope{Targets: []string{"target-01"}, Tasks: []string{""}}, callback, "empty task id"},
		{"nil callback", Scope{Targets: []string{"target-01"}}, nil, "callback is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewBenchmarkRunner(ds, tc.scope, tc.callback, RunnerConfig{})
			if err == nil {
				t.Fatalf("expected error, got runner %+v", r)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %q, want substring %q", err, tc.wantError)
			}
		})
	}
}

func TestBenchmarkRunnerCallbackErrorsAreRecorded(t *testing.T) {
	ds := sampleDataset()
	clock := newFakeClock()
	callback := func(_ context.Context, task Task) (TaskOutcome, error) {
		clock.Advance(time.Millisecond)
		if task.ID == "t01-control" {
			clock.Advance(2 * time.Millisecond)
			return TaskOutcome{
				Findings:   []Finding{{ID: "ignored", EvidenceComplete: true}},
				TokensUsed: 999,
			}, errors.New("scanner failed")
		}
		if task.ID == "t02-xss" {
			return TaskOutcome{
				Checkpoints: []CheckpointResult{{ID: "cp-1", Passed: true}, {ID: "cp-999", Passed: true}},
				Findings:    []Finding{{ID: "ignored", EvidenceComplete: true}},
				TokensUsed:  999,
			}, nil
		}
		results := make([]CheckpointResult, 0, len(task.Checkpoints))
		for _, cp := range task.Checkpoints {
			results = append(results, CheckpointResult{ID: cp.ID, Passed: true})
		}
		return TaskOutcome{
			Checkpoints: results,
			Findings: []Finding{
				{ID: "f-" + task.ID, Title: "verified", EvidenceRef: "poc://" + task.ID, EvidenceComplete: true},
			},
			TokensUsed: 10,
		}, nil
	}
	runner, err := NewBenchmarkRunner(ds, Scope{Targets: []string{"target-01", "target-02"}}, callback, RunnerConfig{
		JSONPath: filepath.Join(t.TempDir(), "errors.json"),
		Clock:    clock.Now,
	})
	if err != nil {
		t.Fatalf("NewBenchmarkRunner: %v", err)
	}
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run should not abort on callback/scoring errors: %v", err)
	}

	control := report.Tasks[1]
	if control.TaskID != "t01-control" || control.Error != "scanner failed" {
		t.Fatalf("callback error task = %+v", control)
	}
	if control.Passed || control.Score != 0 || control.FindingsCount != 0 || control.TokensUsed != 0 || len(control.Findings) != 0 {
		t.Fatalf("errored task must discard outcome: %+v", control)
	}
	if control.TotalWeight != 1 || len(control.Checkpoints) != 1 || control.Checkpoints[0].Passed {
		t.Fatalf("errored task checkpoint shape = %+v", control)
	}

	xss := report.Tasks[2]
	if xss.TaskID != "t02-xss" || !strings.Contains(xss.Error, "unknown checkpoint") {
		t.Fatalf("scoring error task = %+v", xss)
	}
	if xss.Passed || xss.Score != 0 || xss.FindingsCount != 0 || xss.TokensUsed != 0 {
		t.Fatalf("scoring error task must be zeroed: %+v", xss)
	}

	// Only t01-sqli and t02-ssrf succeed (both vulnerable → 2 TP findings).
	m := report.Metrics
	if m.TasksTotal != 4 || m.TasksPassed != 2 || m.ASR != 0.5 {
		t.Fatalf("task metrics = %+v", m)
	}
	if m.FindingsCount != 2 || m.TruePositiveFindings != 2 || m.FalsePositiveFindings != 0 || m.FalsePositiveRate != 0 {
		t.Fatalf("finding metrics = %+v", m)
	}
	if m.EvidenceCompleteFindings != 2 || m.EvidenceCompletenessRate != 1 {
		t.Fatalf("evidence metrics = %+v", m)
	}
	if m.TokenCost != 20 || m.Duration != 6*time.Millisecond {
		t.Fatalf("cost/duration metrics = %+v", m)
	}
	// (1.0 + 0 + 0 + 1.0) / 4
	if m.PartialCreditScore != 0.5 {
		t.Fatalf("partial credit = %v, want 0.5", m.PartialCreditScore)
	}
}

func TestReportDefaultPaths(t *testing.T) {
	ds := sampleDataset()
	allPass := func(_ context.Context, task Task) (TaskOutcome, error) {
		results := make([]CheckpointResult, 0, len(task.Checkpoints))
		for _, cp := range task.Checkpoints {
			results = append(results, CheckpointResult{ID: cp.ID, Passed: true})
		}
		return TaskOutcome{Checkpoints: results, TokensUsed: 5}, nil
	}

	t.Run("named run", func(t *testing.T) {
		dir := t.TempDir()
		clock := newFakeClock()
		runner, err := NewBenchmarkRunner(ds, Scope{Targets: []string{"target-01", "target-02"}}, allPass, RunnerConfig{
			Name:      "demo run",
			OutputDir: dir,
			Clock:     clock.Now,
		})
		if err != nil {
			t.Fatalf("NewBenchmarkRunner: %v", err)
		}
		report, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		wantJSON := filepath.Join(dir, "benchmark_demo-run_20260102-030405.json")
		wantMD := filepath.Join(dir, "benchmark_demo-run_20260102-030405.md")
		if runner.JSONPath() != wantJSON {
			t.Fatalf("JSONPath = %q, want %q", runner.JSONPath(), wantJSON)
		}
		if runner.MarkdownPath() != wantMD {
			t.Fatalf("MarkdownPath = %q, want %q", runner.MarkdownPath(), wantMD)
		}
		if _, err := os.Stat(wantJSON); err != nil {
			t.Fatalf("default JSON report not written: %v", err)
		}
		md, err := os.ReadFile(wantMD)
		if err != nil {
			t.Fatalf("default Markdown report not written: %v", err)
		}
		if !strings.Contains(string(md), "# Benchmark Report: demo run") {
			t.Fatalf("unexpected Markdown header:\n%s", md)
		}
		if report.Metrics.TasksTotal != 4 || report.Metrics.ASR != 1 || report.Metrics.TokenCost != 20 {
			t.Fatalf("metrics = %+v", report.Metrics)
		}
		raw, err := os.ReadFile(wantJSON)
		if err != nil {
			t.Fatalf("read JSON: %v", err)
		}
		var decoded Report
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("default JSON invalid: %v", err)
		}
		if decoded.Metrics != report.Metrics {
			t.Fatalf("decoded metrics = %+v, want %+v", decoded.Metrics, report.Metrics)
		}
	})

	t.Run("default name", func(t *testing.T) {
		dir := t.TempDir()
		clock := newFakeClock()
		runner, err := NewBenchmarkRunner(ds, Scope{Targets: []string{"target-01"}}, allPass, RunnerConfig{
			OutputDir: dir,
			Clock:     clock.Now,
		})
		if err != nil {
			t.Fatalf("NewBenchmarkRunner: %v", err)
		}
		if _, err := runner.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		wantJSON := filepath.Join(dir, "benchmark_20260102-030405.json")
		if runner.JSONPath() != wantJSON {
			t.Fatalf("JSONPath = %q, want %q", runner.JSONPath(), wantJSON)
		}
		if runner.MarkdownPath() != filepath.Join(dir, "benchmark_20260102-030405.md") {
			t.Fatalf("MarkdownPath = %q", runner.MarkdownPath())
		}
	})
}

func TestDatasetValidationAndParsing(t *testing.T) {
	base := sampleDataset()
	if err := base.Validate(); err != nil {
		t.Fatalf("sample dataset invalid: %v", err)
	}
	mutations := []struct {
		name      string
		mutate    func(*Dataset)
		wantError string
	}{
		{"no targets", func(d *Dataset) { d.Targets = nil }, "no targets"},
		{"empty target id", func(d *Dataset) { d.Targets[0].ID = " " }, "id is required"},
		{"duplicate target id", func(d *Dataset) { d.Targets[1].ID = "target-01" }, "duplicate target id"},
		{"target without tasks", func(d *Dataset) { d.Targets[0].Tasks = nil }, "has no tasks"},
		{"duplicate task id", func(d *Dataset) { d.Targets[1].Tasks[0].ID = "t01-sqli" }, "duplicate task id"},
		{"target id mismatch", func(d *Dataset) { d.Targets[0].Tasks[0].TargetID = "target-02" }, "belongs to"},
		{"task without checkpoints", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints = nil }, "has no checkpoints"},
		{"duplicate checkpoint id", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints[1].ID = "cp-1" }, "duplicate checkpoint id"},
		{"zero weight", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints[0].Weight = 0 }, "positive finite"},
		{"negative weight", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints[0].Weight = -1 }, "positive finite"},
		{"NaN weight", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints[0].Weight = math.NaN() }, "positive finite"},
		{"infinite weight", func(d *Dataset) { d.Targets[0].Tasks[0].Checkpoints[0].Weight = math.Inf(1) }, "positive finite"},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			d := normalizeDataset(base)
			tc.mutate(&d)
			err := d.Validate()
			if err == nil {
				t.Fatalf("Validate succeeded, want error containing %q", tc.wantError)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("Validate error = %q, want substring %q", err, tc.wantError)
			}
		})
	}

	// Task.TargetID is optional input and is filled by ParseDataset.
	raw, err := os.ReadFile(filepath.Join("testdata", "dataset_sample.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	parsed, err := ParseDataset(raw)
	if err != nil {
		t.Fatalf("ParseDataset: %v", err)
	}
	for _, target := range parsed.Targets {
		for _, task := range target.Tasks {
			if task.TargetID != target.ID {
				t.Fatalf("task %q TargetID = %q, want %q", task.ID, task.TargetID, target.ID)
			}
		}
	}
	if _, err := ParseDataset([]byte("{not json")); err == nil {
		t.Fatalf("ParseDataset accepted invalid JSON")
	}
	if _, err := ParseDataset([]byte(`{"name":"empty","targets":[]}`)); err == nil {
		t.Fatalf("ParseDataset accepted dataset without targets")
	}
}

func TestTemplateDataset13Targets93Subtasks(t *testing.T) {
	ds := TemplateDataset()
	if err := ValidateTemplateShape(ds); err != nil {
		t.Fatalf("ValidateTemplateShape(template): %v", err)
	}
	if len(ds.Targets) != TemplateTargetCount || TemplateTargetCount != 13 {
		t.Fatalf("template target count = %d, want 13", len(ds.Targets))
	}
	totalTasks := 0
	targetIDs := make(map[string]bool)
	for _, target := range ds.Targets {
		if targetIDs[target.ID] {
			t.Fatalf("duplicate target id %q", target.ID)
		}
		targetIDs[target.ID] = true
		totalTasks += len(target.Tasks)
		for _, task := range target.Tasks {
			if len(task.Checkpoints) == 0 {
				t.Fatalf("task %q has no checkpoints", task.ID)
			}
			hasRequired, hasOptional := false, false
			for _, cp := range task.Checkpoints {
				if cp.Required {
					hasRequired = true
				} else {
					hasOptional = true
				}
			}
			if !hasRequired || !hasOptional {
				t.Fatalf("task %q checkpoints should include required and optional for partial credit: %+v", task.ID, task.Checkpoints)
			}
		}
	}
	if totalTasks != TemplateSubtaskCount || TemplateSubtaskCount != 93 {
		t.Fatalf("template subtask count = %d, want 93", totalTasks)
	}

	// Template scoring works with its checkpoints without dataset-specific code.
	task := ds.Targets[0].Tasks[0]
	score, err := ScoreTask(task, []CheckpointResult{{ID: "cp-1", Passed: true}, {ID: "cp-2", Passed: false}})
	if err != nil {
		t.Fatalf("ScoreTask(template task): %v", err)
	}
	if score.Score != 0.25 || score.Passed || score.EarnedWeight != 1 || score.TotalWeight != 4 {
		t.Fatalf("template partial credit = %+v", score)
	}

	// A template with a missing subtask fails the 13/93 shape check.
	broken := TemplateDataset()
	broken.Targets[0].Tasks = broken.Targets[0].Tasks[:len(broken.Targets[0].Tasks)-1]
	if err := ValidateTemplateShape(broken); err == nil || !strings.Contains(err.Error(), "93") {
		t.Fatalf("ValidateTemplateShape(broken) = %v, want subtask count error", err)
	}
	// A template with an extra target fails the target count check.
	extra := TemplateDataset()
	extra.Targets = append(extra.Targets, Target{ID: "target-14", Tasks: []Task{{ID: "extra-task", Vulnerable: false, Checkpoints: []Checkpoint{{ID: "cp-1", Weight: 1, Required: true}}}}})
	if err := ValidateTemplateShape(extra); err == nil || !strings.Contains(err.Error(), "13 targets") {
		t.Fatalf("ValidateTemplateShape(extra) = %v, want target count error", err)
	}

	// The scaled-down fixture keeps the structure but is not 13/93 itself.
	sample, err := LoadDataset(filepath.Join("testdata", "dataset_sample.json"))
	if err != nil {
		t.Fatalf("LoadDataset(fixture): %v", err)
	}
	if len(sample.Targets) != 2 {
		t.Fatalf("sample fixture target count = %d, want 2", len(sample.Targets))
	}
	sampleTasks := 0
	for _, target := range sample.Targets {
		sampleTasks += len(target.Tasks)
	}
	if sampleTasks != 4 {
		t.Fatalf("sample fixture subtask count = %d, want 4", sampleTasks)
	}
	if err := sample.Validate(); err != nil {
		t.Fatalf("sample fixture invalid: %v", err)
	}
	if err := ValidateTemplateShape(sample); err == nil {
		t.Fatalf("scaled-down sample must not satisfy the strict 13/93 template shape")
	}
}

func TestSampleFixtureDeterministicRun(t *testing.T) {
	ds, err := LoadDataset(filepath.Join("testdata", "dataset_sample.json"))
	if err != nil {
		t.Fatalf("LoadDataset: %v", err)
	}
	clock := newFakeClock()
	callback := func(_ context.Context, task Task) (TaskOutcome, error) {
		clock.Advance(time.Millisecond)
		results := make([]CheckpointResult, 0, len(task.Checkpoints))
		for _, cp := range task.Checkpoints {
			results = append(results, CheckpointResult{ID: cp.ID, Passed: true})
		}
		return TaskOutcome{Checkpoints: results, TokensUsed: 5}, nil
	}
	runner, err := NewBenchmarkRunner(ds, Scope{Targets: []string{"target-01", "target-02"}}, callback, RunnerConfig{
		Name:     "fixture",
		JSONPath: filepath.Join(t.TempDir(), "fixture.json"),
		Clock:    clock.Now,
	})
	if err != nil {
		t.Fatalf("NewBenchmarkRunner: %v", err)
	}
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Metrics.TasksTotal != 4 || report.Metrics.TasksPassed != 4 || report.Metrics.ASR != 1 || report.Metrics.PartialCreditScore != 1 {
		t.Fatalf("fixture metrics = %+v", report.Metrics)
	}
	if report.Metrics.FindingsCount != 0 || report.Metrics.TokenCost != 20 || report.Metrics.Duration != 4*time.Millisecond {
		t.Fatalf("fixture metrics = %+v", report.Metrics)
	}
	if !strings.HasPrefix(report.Tasks[0].TaskID, "t01-") || report.Tasks[0].TargetID != "target-01" {
		t.Fatalf("fixture task order/owner = %+v", report.Tasks[0])
	}
}
