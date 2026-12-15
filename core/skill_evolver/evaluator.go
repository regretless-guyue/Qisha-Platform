package skill_evolver

import (
	"fmt"
	"math"
	"strings"
)

// EvaluatorConfig 定义评估分数中的惩罚权重。
//
// Score = ASR - FalsePositivePenalty*FPR - CostPenalty*min(AverageCost/CostBudget, 1)
//
// 其中 ASR 为验证成功次数 / 总次数，FPR 为误报次数 / 总次数，AverageCost 为
// 单次平均成本。误报与成本惩罚均有界，不会把正收益抵消成无界负数。
type EvaluatorConfig struct {
	FalsePositivePenalty float64 `json:"false_positive_penalty"`
	CostPenalty          float64 `json:"cost_penalty"`
	CostBudget           float64 `json:"cost_budget"`
}

// DefaultEvaluatorConfig 返回默认评估权重：误报率惩罚 0.5，成本惩罚 0.25，
// 单次试验成本预算 1.0。
func DefaultEvaluatorConfig() EvaluatorConfig {
	return EvaluatorConfig{
		FalsePositivePenalty: 0.5,
		CostPenalty:          0.25,
		CostBudget:           1.0,
	}
}

func validateEvaluatorConfig(c EvaluatorConfig) error {
	for label, value := range map[string]float64{
		"false_positive_penalty": c.FalsePositivePenalty,
		"cost_penalty":           c.CostPenalty,
		"cost_budget":            c.CostBudget,
	} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("%w: %s must be finite", ErrConfig, label)
		}
	}
	if c.FalsePositivePenalty < 0 {
		return fmt.Errorf("%w: false_positive_penalty must be >= 0", ErrConfig)
	}
	if c.CostPenalty < 0 {
		return fmt.Errorf("%w: cost_penalty must be >= 0", ErrConfig)
	}
	if c.CostBudget <= 0 {
		return fmt.Errorf("%w: cost_budget must be > 0", ErrConfig)
	}
	return nil
}

// TrialOutcome 是一次验证用例的结果。
//
// Succeeded 表示该用例经过独立验证确实成功；FalsePositive 表示技能声称
// 成功但独立验证未通过。二者不能同时为 true。Cost 是非负成本（可为 token、
// 请求数或时间等同一量纲的归一化成本）。
type TrialOutcome struct {
	CaseID        string  `json:"case_id"`
	Succeeded     bool    `json:"succeeded"`
	FalsePositive bool    `json:"false_positive,omitempty"`
	Cost          float64 `json:"cost"`
}

// ScoreMetrics 是评估分数的可审计明细，其中两个 Penalty 字段是已经乘过
// 权重与比率的实际扣分值。
type ScoreMetrics struct {
	Trials               int     `json:"trials"`
	Successes            int     `json:"successes"`
	FalsePositives       int     `json:"false_positives"`
	ASR                  float64 `json:"asr"`
	FalsePositiveRate    float64 `json:"false_positive_rate"`
	TotalCost            float64 `json:"total_cost"`
	AverageCost          float64 `json:"average_cost"`
	CostRatio            float64 `json:"cost_ratio"`
	FalsePositivePenalty float64 `json:"false_positive_penalty"`
	CostPenalty          float64 `json:"cost_penalty"`
}

// Score 是 SkillEvaluator 的确定性输出。
type Score struct {
	Value   float64      `json:"score"`
	Metrics ScoreMetrics `json:"metrics"`
}

// SkillEvaluator 把验证结果确定性地换算为分数，不执行技能、不调用 LLM、
// 不访问网络。相同 outcomes 与配置总是得到相同 Score。
type SkillEvaluator struct {
	cfg EvaluatorConfig
}

// NewSkillEvaluator 构造评估器。传入零值 EvaluatorConfig 时使用
// DefaultEvaluatorConfig；其余配置必须满足权重非负、预算为正且全部有限。
func NewSkillEvaluator(cfg EvaluatorConfig) (*SkillEvaluator, error) {
	if cfg == (EvaluatorConfig{}) {
		cfg = DefaultEvaluatorConfig()
	}
	if err := validateEvaluatorConfig(cfg); err != nil {
		return nil, err
	}
	return &SkillEvaluator{cfg: cfg}, nil
}

// Config 返回评估器配置副本。
func (e *SkillEvaluator) Config() EvaluatorConfig {
	if e == nil {
		return EvaluatorConfig{}
	}
	return e.cfg
}

func validateTrialOutcome(o TrialOutcome) error {
	if strings.TrimSpace(o.CaseID) == "" {
		return fmt.Errorf("%w: case_id is required", ErrInvalidOutcome)
	}
	if o.Succeeded && o.FalsePositive {
		return fmt.Errorf("%w: case %q cannot be both succeeded and a false positive", ErrInvalidOutcome, o.CaseID)
	}
	if math.IsNaN(o.Cost) || math.IsInf(o.Cost, 0) {
		return fmt.Errorf("%w: case %q cost must be finite", ErrInvalidOutcome, o.CaseID)
	}
	if o.Cost < 0 {
		return fmt.Errorf("%w: case %q cost must be >= 0", ErrInvalidOutcome, o.CaseID)
	}
	return nil
}

func validateTrialOutcomes(outcomes []TrialOutcome) error {
	if len(outcomes) == 0 {
		return ErrNoOutcomes
	}
	seen := make(map[string]struct{}, len(outcomes))
	for i, o := range outcomes {
		if err := validateTrialOutcome(o); err != nil {
			return fmt.Errorf("outcome[%d]: %w", i, err)
		}
		if _, exists := seen[o.CaseID]; exists {
			return fmt.Errorf("outcome[%d]: %w: duplicate case_id %q", i, ErrInvalidOutcome, o.CaseID)
		}
		seen[o.CaseID] = struct{}{}
	}
	return nil
}

// Evaluate 计算一次评估分数。outcomes 至少包含一条且 case_id 不可重复；
// 存在非法结果时返回错误而不是静默修正。
func (e *SkillEvaluator) Evaluate(outcomes []TrialOutcome) (Score, error) {
	if e == nil {
		return Score{}, fmt.Errorf("%w: evaluator is nil", ErrConfig)
	}
	if err := validateTrialOutcomes(outcomes); err != nil {
		return Score{}, err
	}

	var (
		successes, falsePositives int
		totalCost                 float64
	)
	for _, o := range outcomes {
		if o.Succeeded {
			successes++
		}
		if o.FalsePositive {
			falsePositives++
		}
		totalCost += o.Cost
	}
	n := float64(len(outcomes))
	asr := float64(successes) / n
	fpr := float64(falsePositives) / n
	averageCost := totalCost / n
	costRatio := averageCost / e.cfg.CostBudget
	if costRatio > 1 {
		costRatio = 1
	}
	falsePositivePenalty := e.cfg.FalsePositivePenalty * fpr
	costPenalty := e.cfg.CostPenalty * costRatio
	value := asr - falsePositivePenalty - costPenalty

	return Score{
		Value: value,
		Metrics: ScoreMetrics{
			Trials:               len(outcomes),
			Successes:            successes,
			FalsePositives:       falsePositives,
			ASR:                  asr,
			FalsePositiveRate:    fpr,
			TotalCost:            totalCost,
			AverageCost:          averageCost,
			CostRatio:            costRatio,
			FalsePositivePenalty: falsePositivePenalty,
			CostPenalty:          costPenalty,
		},
	}, nil
}

// AnalyzeFailures 把验证结果确定性地归类为失败分析：
//   - FalsePositive：误报（优先级最高，即使该用例同时未成功也只记误报）；
//   - 未成功且非误报：missed；
//   - 成功但单次成本超过 costBudget：excess_cost；
//   - 其余成功且成本在预算内：无失败。
//
// 每条失败用例会产生一条 FailureCase，CaseID 与输入一一对应。
func AnalyzeFailures(skillName string, outcomes []TrialOutcome, costBudget float64) (FailureAnalysis, error) {
	if err := ValidateSkillName(skillName); err != nil {
		return FailureAnalysis{}, err
	}
	if math.IsNaN(costBudget) || math.IsInf(costBudget, 0) || costBudget <= 0 {
		return FailureAnalysis{}, fmt.Errorf("%w: cost budget must be a finite positive number", ErrInvalidFailure)
	}
	if err := validateTrialOutcomes(outcomes); err != nil {
		return FailureAnalysis{}, err
	}

	analysis := FailureAnalysis{
		SkillName: skillName,
		Failures:  make([]FailureCase, 0),
	}
	for _, o := range outcomes {
		switch {
		case o.FalsePositive:
			analysis.Failures = append(analysis.Failures, FailureCase{
				CaseID: o.CaseID,
				Kind:   FailureFalsePositive,
				Detail: "claimed success without independent validation",
				Cost:   o.Cost,
			})
		case !o.Succeeded:
			analysis.Failures = append(analysis.Failures, FailureCase{
				CaseID: o.CaseID,
				Kind:   FailureMissed,
				Detail: "no verified success",
				Cost:   o.Cost,
			})
		case o.Cost > costBudget:
			analysis.Failures = append(analysis.Failures, FailureCase{
				CaseID: o.CaseID,
				Kind:   FailureExcessCost,
				Detail: fmt.Sprintf("cost %.4g exceeded per-case budget %.4g", o.Cost, costBudget),
				Cost:   o.Cost,
			})
		}
	}
	return analysis, nil
}
