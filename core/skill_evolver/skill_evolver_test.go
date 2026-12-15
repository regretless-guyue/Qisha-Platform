package skill_evolver

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func demoSkill(name string) Skill {
	return Skill{
		Name:         name,
		Description:  "demo skill for tests",
		Version:      1,
		Status:       StatusShadow,
		Tags:         []string{"demo"},
		Instructions: "先收集证据，再做独立复核，最后按成本预算停止。\n",
		RunPy:        "print('demo evidence verify cost')\n",
	}
}

func TestValidateAndEvaluator(t *testing.T) {
	if err := ValidateSkill(demoSkill("probe-demo")); err != nil {
		t.Fatalf("valid skill rejected: %v", err)
	}
	if err := ValidateSkillName("../escape"); !errors.Is(err, ErrInvalidSkillName) {
		t.Fatalf("path name error = %v", err)
	}
	bad := demoSkill("probe-demo")
	bad.RunPy = "  "
	if err := ValidateSkill(bad); !errors.Is(err, ErrInvalidSkill) {
		t.Fatalf("empty runpy error = %v", err)
	}

	evaluator, err := NewSkillEvaluator(EvaluatorConfig{})
	if err != nil {
		t.Fatal(err)
	}
	outcomes := []TrialOutcome{
		{CaseID: "ok1", Succeeded: true, Cost: 0.2},
		{CaseID: "ok2", Succeeded: true, Cost: 0.2},
		{CaseID: "miss", Succeeded: false, Cost: 0.2},
		{CaseID: "fp", FalsePositive: true, Cost: 0.2},
	}
	score, err := evaluator.Evaluate(outcomes)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(score.Metrics.ASR-0.5) > 1e-9 || math.Abs(score.Metrics.FalsePositiveRate-0.25) > 1e-9 {
		t.Fatalf("metrics = %+v", score.Metrics)
	}
	if math.Abs(score.Value-(0.5-0.125-0.05)) > 1e-9 {
		t.Fatalf("score = %.9f metrics=%+v", score.Value, score.Metrics)
	}
	if _, err := NewSkillEvaluator(EvaluatorConfig{CostBudget: -1}); !errors.Is(err, ErrConfig) {
		t.Fatalf("bad config error = %v", err)
	}
	if _, err := evaluator.Evaluate([]TrialOutcome{{CaseID: "x", Succeeded: true, FalsePositive: true}}); !errors.Is(err, ErrInvalidOutcome) {
		t.Fatalf("contradictory outcome error = %v", err)
	}

	analysis, err := AnalyzeFailures("probe-demo", []TrialOutcome{
		{CaseID: "fp", FalsePositive: true, Cost: 0.1},
		{CaseID: "miss", Succeeded: false, Cost: 0.1},
		{CaseID: "slow", Succeeded: true, Cost: 2},
		{CaseID: "ok", Succeeded: true, Cost: 0.5},
	}, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make([]FailureKind, len(analysis.Failures))
	for i, f := range analysis.Failures {
		kinds[i] = f.Kind
	}
	want := []FailureKind{FailureFalsePositive, FailureMissed, FailureExcessCost}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
}

func TestStoreLifecycleAndShadowResolution(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSkillStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	skill := demoSkill("probe-demo")
	if err := store.Save(skill); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve("probe-demo"); !errors.Is(err, ErrSkillNotPromoted) {
		t.Fatalf("resolve shadow error = %v", err)
	}
	resolved, err := store.Resolve("probe-demo", AllowShadow())
	if err != nil {
		t.Fatalf("resolve with shadow: %v", err)
	}
	resolved.Tags[0] = "mutated"
	again, _ := store.Get("probe-demo")
	if again.Tags[0] != "demo" {
		t.Fatalf("store returned aliased tags: %v", again.Tags)
	}
	reopened, err := NewSkillStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Get("probe-demo"); err != nil || strings.TrimSpace(got.Instructions) != strings.TrimSpace(skill.Instructions) {
		t.Fatalf("reloaded skill = %+v err=%v", got, err)
	}
	archived := demoSkill("probe-demo")
	archived.Status = StatusArchived
	if err := store.Save(archived); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve("probe-demo", AllowShadow()); !errors.Is(err, ErrSkillNotPromoted) {
		t.Fatalf("resolve archived error = %v", err)
	}
	if _, err := store.Get("missing"); !errors.Is(err, ErrSkillNotFound) {
		t.Fatalf("missing get error = %v", err)
	}
}

func TestUCBSelectorEligibilityAndUpdate(t *testing.T) {
	selector, err := NewUCBSelector(1.0, false)
	if err != nil {
		t.Fatal(err)
	}
	p1, p2 := demoSkill("probe-a"), demoSkill("probe-b")
	p1.Status, p2.Status = StatusPromoted, StatusPromoted
	s1, a1 := demoSkill("probe-s"), demoSkill("probe-x")
	a1.Status = StatusArchived
	sel, err := selector.Select([]Skill{p2, a1, s1, p1})
	if err != nil {
		t.Fatal(err)
	}
	if sel.Name != "probe-a" {
		t.Fatalf("first selection = %+v", sel)
	}
	if err := selector.Update("probe-a", 1.5); err != nil {
		t.Fatal(err)
	}
	stats, ok := selector.Stats("probe-a")
	if !ok || stats.Pulls != 1 || stats.TotalReward != 1 || stats.MeanReward != 1 {
		t.Fatalf("clamped stats = %+v ok=%v", stats, ok)
	}
	sel, _ = selector.Select([]Skill{p2, s1, p1})
	if sel.Name != "probe-b" {
		t.Fatalf("untried selection = %+v", sel)
	}
	strict, _ := NewUCBSelector(1.0, true)
	for i := 0; i < 2; i++ {
		_ = strict.Update("probe-a", 0.2)
	}
	sel, _ = strict.Select([]Skill{p1, p2, s1})
	if sel.Name != "probe-b" {
		t.Fatalf("promoted-only selection = %+v", sel)
	}
	if _, err := strict.Select([]Skill{s1, a1}); !errors.Is(err, ErrNoEligibleSkills) {
		t.Fatalf("no eligible error = %v", err)
	}
	if err := selector.Update("Bad Name", 0.5); !errors.Is(err, ErrInvalidSkillName) {
		t.Fatalf("invalid arm error = %v", err)
	}
}

func TestMutatorDeterminismAndValidation(t *testing.T) {
	mutator := NewSkillMutator()
	base, peer := demoSkill("probe-demo"), demoSkill("peer-demo")
	analysis := FailureAnalysis{SkillName: "probe-demo", Failures: []FailureCase{
		{CaseID: "c1", Kind: FailureMissed, Detail: "no verified success"},
		{CaseID: "c2", Kind: FailureFalsePositive, Detail: "unverified claim"},
	}}
	first, err := mutator.Generate(base, analysis, []Skill{base, peer})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 3 || first[0].Kind != MutationRefine || first[1].Kind != MutationCombine || first[2].Kind != MutationDiscover {
		t.Fatalf("candidates = %+v", first)
	}
	second, err := mutator.Generate(base, analysis, []Skill{peer, base})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("Generate is not deterministic or depends on library order")
	}
	seen := map[string]bool{}
	for _, candidate := range first {
		if err := ValidateSkill(candidate.Skill); err != nil {
			t.Fatalf("invalid candidate %s: %v", candidate.Skill.Name, err)
		}
		if candidate.Skill.Status != StatusShadow {
			t.Fatalf("candidate status = %s", candidate.Skill.Status)
		}
		if seen[candidate.Skill.Name] {
			t.Fatalf("duplicate candidate name %q", candidate.Skill.Name)
		}
		seen[candidate.Skill.Name] = true
		if strings.TrimSpace(candidate.Rationale) == "" {
			t.Fatal("candidate rationale is empty")
		}
	}
	if first[0].Skill.Version != base.Version+1 {
		t.Fatalf("refine version = %d", first[0].Skill.Version)
	}
	combineAB, err := mutator.Combine(base, peer, analysis)
	if err != nil {
		t.Fatal(err)
	}
	combineBA, err := mutator.Combine(peer, base, analysis)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(combineAB, combineBA) {
		t.Fatal("Combine is not symmetric")
	}
	if _, err := mutator.Combine(base, base, analysis); !errors.Is(err, ErrInvalidSkill) {
		t.Fatalf("self-combine error = %v", err)
	}
	wrongSkill := analysis
	wrongSkill.SkillName = "another-demo"
	if _, err := mutator.Generate(base, wrongSkill, nil); !errors.Is(err, ErrInvalidFailure) {
		t.Fatalf("analysis skill mismatch error = %v", err)
	}
	empty, err := mutator.Generate(base, FailureAnalysis{SkillName: "probe-demo"}, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty failures candidates=%+v err=%v", empty, err)
	}
}

func TestPromoterShadowToPromotedWithEvidence(t *testing.T) {
	store := NewMemorySkillStore()
	skill := demoSkill("probe-promote")
	if err := store.Save(skill); err != nil {
		t.Fatal(err)
	}
	runner, err := NewHeuristicTrialRunner(DefaultHeuristicCases())
	if err != nil {
		t.Fatal(err)
	}
	outcomes, err := runner.Run(context.Background(), skill)
	if err != nil {
		t.Fatal(err)
	}
	evaluator, err := NewSkillEvaluator(EvaluatorConfig{})
	if err != nil {
		t.Fatal(err)
	}
	promoter, err := NewSkillPromoter(store, evaluator, PromotionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := promoter.Promote(skill, outcomes)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Promoted || decision.Skill.Status != StatusPromoted || decision.Skill.Validation == nil {
		t.Fatalf("promotion decision = %+v", decision)
	}
	if decision.Evidence.Fingerprint != SkillFingerprint(skill) || !decision.Evidence.Passed || len(decision.Evidence.Reasons) != 0 {
		t.Fatalf("evidence = %+v", decision.Evidence)
	}
	stored, err := store.Resolve("probe-promote")
	if err != nil {
		t.Fatalf("resolve promoted: %v", err)
	}
	if err := ValidateSkill(stored); err != nil {
		t.Fatalf("persisted promoted skill invalid: %v", err)
	}
	if _, err := promoter.Promote(decision.Skill, outcomes); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("re-promote error = %v", err)
	}

	failing := demoSkill("probe-failing")
	if err := store.Save(failing); err != nil {
		t.Fatal(err)
	}
	report, err := promoter.Assess(failing, []TrialOutcome{
		{CaseID: "a", Succeeded: true, Cost: 0.1},
		{CaseID: "b", Succeeded: true, Cost: 0.1},
		{CaseID: "c", FalsePositive: true, Cost: 0.1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Promoted || report.Evidence.Passed || len(report.Evidence.Reasons) == 0 {
		t.Fatalf("failing report = %+v", report)
	}
	still, _ := store.Get("probe-failing")
	if still.Status != StatusShadow {
		t.Fatalf("failing skill status changed to %s", still.Status)
	}

	tampered := skill
	tampered.Instructions += "\nchanged"
	if _, err := promoter.Promote(tampered, outcomes); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("tampered promote error = %v", err)
	}
}
