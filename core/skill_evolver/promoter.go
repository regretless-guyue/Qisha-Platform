package skill_evolver

import (
	"fmt"
	"math"
)

// PromotionConfig 定义 shadow -> promoted 的晋升门槛。所有门槛均为闭区间：
// 达到阈值即通过（Score >= MinScore、ASR >= MinASR、AverageCost <=
// MaxAverageCost 等）。
type PromotionConfig struct {
	MinScore             float64 `json:"min_score"`
	MinASR               float64 `json:"min_asr"`
	MaxFalsePositiveRate float64 `json:"max_false_positive_rate"`
	MaxAverageCost       float64 `json:"max_average_cost"`
	MinTrials            int     `json:"min_trials"`
}

// DefaultPromotionConfig 返回默认晋升门槛：至少 3 条验证用例，分数不低于
// 0.7，ASR 不低于 0.6，误报率不高于 0.05，平均成本不高于 1.0。
func DefaultPromotionConfig() PromotionConfig {
	return PromotionConfig{
		MinScore:             0.7,
		MinASR:               0.6,
		MaxFalsePositiveRate: 0.05,
		MaxAverageCost:       1.0,
		MinTrials:            3,
	}
}

func validatePromotionConfig(c PromotionConfig) error {
	if math.IsNaN(c.MinScore) || math.IsInf(c.MinScore, 0) {
		return fmt.Errorf("%w: min_score must be finite", ErrConfig)
	}
	if math.IsNaN(c.MinASR) || math.IsInf(c.MinASR, 0) || c.MinASR < 0 || c.MinASR > 1 {
		return fmt.Errorf("%w: min_asr must be within [0,1]", ErrConfig)
	}
	if math.IsNaN(c.MaxFalsePositiveRate) || math.IsInf(c.MaxFalsePositiveRate, 0) ||
		c.MaxFalsePositiveRate < 0 || c.MaxFalsePositiveRate > 1 {
		return fmt.Errorf("%w: max_false_positive_rate must be within [0,1]", ErrConfig)
	}
	if math.IsNaN(c.MaxAverageCost) || math.IsInf(c.MaxAverageCost, 0) || c.MaxAverageCost < 0 {
		return fmt.Errorf("%w: max_average_cost must be finite and >= 0", ErrConfig)
	}
	if c.MinTrials < 1 {
		return fmt.Errorf("%w: min_trials must be >= 1", ErrConfig)
	}
	return nil
}

// thresholdFailures 返回 Score 未达到 cfg 门槛的全部原因（按固定顺序）。
// 空切片表示所有门槛均满足。评估器与晋升校验共用该函数，避免口径漂移。
func thresholdFailures(score Score, cfg PromotionConfig) []string {
	reasons := make([]string, 0, 5)
	m := score.Metrics
	if m.Trials < cfg.MinTrials {
		reasons = append(reasons, fmt.Sprintf("trials %d < min_trials %d", m.Trials, cfg.MinTrials))
	}
	if score.Value < cfg.MinScore {
		reasons = append(reasons, fmt.Sprintf("score %.6g < min_score %.6g", score.Value, cfg.MinScore))
	}
	if m.ASR < cfg.MinASR {
		reasons = append(reasons, fmt.Sprintf("asr %.6g < min_asr %.6g", m.ASR, cfg.MinASR))
	}
	if m.FalsePositiveRate > cfg.MaxFalsePositiveRate {
		reasons = append(reasons, fmt.Sprintf("false_positive_rate %.6g > max_false_positive_rate %.6g",
			m.FalsePositiveRate, cfg.MaxFalsePositiveRate))
	}
	if m.AverageCost > cfg.MaxAverageCost {
		reasons = append(reasons, fmt.Sprintf("average_cost %.6g > max_average_cost %.6g",
			m.AverageCost, cfg.MaxAverageCost))
	}
	return reasons
}

// ValidationEvidence 是晋升时产生并随技能持久化的验证证据。它记录当时的
// 分数明细、逐用例结果、门槛配置与技能内容指纹，可用于审计与复现。
type ValidationEvidence struct {
	SkillName    string          `json:"skill_name"`
	SkillVersion int             `json:"skill_version"`
	Fingerprint  string          `json:"fingerprint"`
	Score        Score           `json:"score"`
	Trials       []TrialOutcome  `json:"trials"`
	Thresholds   PromotionConfig `json:"thresholds"`
	Passed       bool            `json:"passed"`
	Reasons      []string        `json:"reasons,omitempty"`
}

// PromotionDecision 是一次晋升评估的结果。Promoted 为 true 且返回的 error
// 为 nil 时，Skill 是已写入技能库的 promoted 技能；未达门槛时 Promoted 为
// false、Skill 保持 shadow、Evidence.Reasons 说明未通过原因。
type PromotionDecision struct {
	Promoted bool               `json:"promoted"`
	Skill    Skill              `json:"skill"`
	Evidence ValidationEvidence `json:"evidence"`
}

// SkillPromoter 负责把技能库中的 shadow 技能按门槛晋升为 promoted，并写入
// 验证证据。它只允许真实的 shadow -> promoted 单步迁移：输入技能必须已经
// 以相同的名称与内容指纹存在于 store 中且状态为 shadow。
type SkillPromoter struct {
	store     *SkillStore
	evaluator *SkillEvaluator
	cfg       PromotionConfig
}

// NewSkillPromoter 构造晋升器。零值 PromotionConfig 使用默认门槛；其余配置
// 必须通过合法性校验。
func NewSkillPromoter(store *SkillStore, evaluator *SkillEvaluator, cfg PromotionConfig) (*SkillPromoter, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: skill store is required", ErrConfig)
	}
	if evaluator == nil {
		return nil, fmt.Errorf("%w: skill evaluator is required", ErrConfig)
	}
	if cfg == (PromotionConfig{}) {
		cfg = DefaultPromotionConfig()
	}
	if err := validatePromotionConfig(cfg); err != nil {
		return nil, err
	}
	return &SkillPromoter{store: store, evaluator: evaluator, cfg: cfg}, nil
}

// Config 返回晋升门槛副本。
func (p *SkillPromoter) Config() PromotionConfig {
	if p == nil {
		return PromotionConfig{}
	}
	return p.cfg
}

// Assess 只评估是否达到门槛并生成完整验证证据，不改变技能或技能库状态。
// 它不要求技能已存入 store，可用于预检；真正晋升请调用 Promote。
func (p *SkillPromoter) Assess(skill Skill, outcomes []TrialOutcome) (PromotionDecision, error) {
	if p == nil || p.evaluator == nil {
		return PromotionDecision{}, fmt.Errorf("%w: skill promoter is not configured", ErrConfig)
	}
	if err := ValidateSkill(skill); err != nil {
		return PromotionDecision{}, err
	}
	score, err := p.evaluator.Evaluate(outcomes)
	if err != nil {
		return PromotionDecision{}, err
	}
	reasons := thresholdFailures(score, p.cfg)
	evidence := ValidationEvidence{
		SkillName:    skill.Name,
		SkillVersion: skill.Version,
		Fingerprint:  SkillFingerprint(skill),
		Score:        score,
		Trials:       cloneTrialOutcomes(outcomes),
		Thresholds:   p.cfg,
		Passed:       len(reasons) == 0,
		Reasons:      reasons,
	}
	return PromotionDecision{
		Promoted: evidence.Passed,
		Skill:    cloneSkill(skill),
		Evidence: evidence,
	}, nil
}

// Promote 对已存入 store 的 shadow 技能执行晋升：
//   - 先校验 store 中的 shadow 与传入技能名称、内容指纹一致，防止绕过技能库
//     直接“空降”promoted 技能；
//   - 重新计算评估分数与证据；未达门槛时返回 Promoted=false，不修改技能库；
//   - 达到门槛时写入 Status=promoted 与 Validation 证据并保存到 store。
//
// 对 promoted 或 archived 技能再次调用返回 ErrInvalidTransition。
func (p *SkillPromoter) Promote(skill Skill, outcomes []TrialOutcome) (PromotionDecision, error) {
	if p == nil || p.store == nil || p.evaluator == nil {
		return PromotionDecision{}, fmt.Errorf("%w: skill promoter is not configured", ErrConfig)
	}
	stored, err := p.store.Get(skill.Name)
	if err != nil {
		return PromotionDecision{}, err
	}
	if stored.Status != StatusShadow {
		return PromotionDecision{}, fmt.Errorf("%w: skill %q must be shadow before promotion (stored status is %q)",
			ErrInvalidTransition, skill.Name, stored.Status)
	}
	if skill.Status != StatusShadow {
		return PromotionDecision{}, fmt.Errorf("%w: input skill %q must have status shadow, got %q",
			ErrInvalidTransition, skill.Name, skill.Status)
	}
	if err := ValidateSkill(skill); err != nil {
		return PromotionDecision{}, err
	}
	if SkillFingerprint(stored) != SkillFingerprint(skill) {
		return PromotionDecision{}, fmt.Errorf("%w: input skill %q differs from the stored shadow skill",
			ErrInvalidTransition, skill.Name)
	}

	decision, err := p.Assess(skill, outcomes)
	if err != nil {
		return PromotionDecision{}, err
	}
	if !decision.Promoted {
		// 未达门槛：技能库中的 shadow 保持不变，证据只随返回值提供给调用方。
		decision.Skill = cloneSkill(stored)
		return decision, nil
	}

	promoted := cloneSkill(skill)
	promoted.Status = StatusPromoted
	evidence := decision.Evidence
	promoted.Validation = &evidence
	if err := p.store.Save(promoted); err != nil {
		return PromotionDecision{}, fmt.Errorf("skill_evolver: save promoted skill %q: %w", promoted.Name, err)
	}
	decision.Skill = cloneSkill(promoted)
	return decision, nil
}
