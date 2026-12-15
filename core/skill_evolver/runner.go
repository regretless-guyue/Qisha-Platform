package skill_evolver

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// TrialRunner 为技能产出一组验证结果。真实部署可注入执行基准测试的实现；
// 单元测试与离线演示可使用 TrialRunnerFunc 或 HeuristicTrialRunner。
// 本包自带的实现都不访问网络、不执行 run.py。
type TrialRunner interface {
	Run(ctx context.Context, skill Skill) ([]TrialOutcome, error)
}

// TrialRunnerFunc 让普通函数适配 TrialRunner。
type TrialRunnerFunc func(ctx context.Context, skill Skill) ([]TrialOutcome, error)

// Run 调用底层函数。nil 函数返回配置错误。
func (f TrialRunnerFunc) Run(ctx context.Context, skill Skill) ([]TrialOutcome, error) {
	if f == nil {
		return nil, fmt.Errorf("%w: trial runner func is nil", ErrConfig)
	}
	return f(ctx, skill)
}

// HeuristicCase 描述一个“关键词存在性”检查用例。Keywords 中任意一个关键词
// 出现在技能的 Instructions 或 RunPy 中（不区分大小写）即视为该用例成功。
type HeuristicCase struct {
	ID       string   `json:"id"`
	Keywords []string `json:"keywords"`
	Cost     float64  `json:"cost"`
}

// HeuristicTrialRunner 是内置的离线确定性 TrialRunner，仅用于无外部基准时的
// 结构完整性冒烟评估。它只检查关键词是否出现，不能证明技能在真实任务中的
// 有效性；它也不会产生 FalsePositive 结果。真实晋升验证应注入真正的
// TrialRunner。相同技能内容总是产生相同 outcomes。
type HeuristicTrialRunner struct {
	cases []HeuristicCase
}

// DefaultHeuristicCases 返回默认的三条结构检查：证据、独立复核、成本预算。
// 关键词同时覆盖中英文常见写法，每条用例成本为 0.1。
func DefaultHeuristicCases() []HeuristicCase {
	return []HeuristicCase{
		{ID: "evidence-check", Keywords: []string{"证据", "evidence"}, Cost: 0.1},
		{ID: "false-positive-guard", Keywords: []string{"复核", "verify", "false positive", "false-positive"}, Cost: 0.1},
		{ID: "budget-guard", Keywords: []string{"成本", "预算", "cost", "budget"}, Cost: 0.1},
	}
}

// NewHeuristicTrialRunner 校验并复制用例列表。至少需要一条用例；每条用例
// 必须有非空唯一 ID、至少一个非空关键词，成本必须有限且非负。
func NewHeuristicTrialRunner(cases []HeuristicCase) (*HeuristicTrialRunner, error) {
	if len(cases) == 0 {
		return nil, fmt.Errorf("%w: heuristic runner requires at least one case", ErrConfig)
	}
	seen := make(map[string]struct{}, len(cases))
	normalized := make([]HeuristicCase, 0, len(cases))
	for i, item := range cases {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			return nil, fmt.Errorf("%w: heuristic case[%d] id is required", ErrConfig, i)
		}
		if _, exists := seen[id]; exists {
			return nil, fmt.Errorf("%w: duplicate heuristic case id %q", ErrConfig, id)
		}
		seen[id] = struct{}{}
		if math.IsNaN(item.Cost) || math.IsInf(item.Cost, 0) || item.Cost < 0 {
			return nil, fmt.Errorf("%w: heuristic case %q cost must be finite and >= 0", ErrConfig, id)
		}
		keywords := make([]string, 0, len(item.Keywords))
		seenKeywords := make(map[string]struct{}, len(item.Keywords))
		for _, keyword := range item.Keywords {
			keyword = strings.TrimSpace(keyword)
			if keyword == "" {
				return nil, fmt.Errorf("%w: heuristic case %q contains an empty keyword", ErrConfig, id)
			}
			key := strings.ToLower(keyword)
			if _, exists := seenKeywords[key]; exists {
				continue
			}
			seenKeywords[key] = struct{}{}
			keywords = append(keywords, keyword)
		}
		if len(keywords) == 0 {
			return nil, fmt.Errorf("%w: heuristic case %q requires at least one keyword", ErrConfig, id)
		}
		normalized = append(normalized, HeuristicCase{ID: id, Keywords: keywords, Cost: item.Cost})
	}
	return &HeuristicTrialRunner{cases: normalized}, nil
}

// Run 实现 TrialRunner。
func (r *HeuristicTrialRunner) Run(ctx context.Context, skill Skill) ([]TrialOutcome, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: heuristic runner is nil", ErrConfig)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	haystack := strings.ToLower(skill.Instructions + "\n" + skill.RunPy)
	outcomes := make([]TrialOutcome, 0, len(r.cases))
	for _, item := range r.cases {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		matched := false
		for _, keyword := range item.Keywords {
			if strings.Contains(haystack, strings.ToLower(keyword)) {
				matched = true
				break
			}
		}
		outcomes = append(outcomes, TrialOutcome{
			CaseID:    item.ID,
			Succeeded: matched,
			Cost:      item.Cost,
		})
	}
	return outcomes, nil
}
