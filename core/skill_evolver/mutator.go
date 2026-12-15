package skill_evolver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// FailureKind 是失败分析的确定性分类。
type FailureKind string

const (
	// FailureMissed 表示用例未成功且不属于误报。
	FailureMissed FailureKind = "missed"
	// FailureFalsePositive 表示技能声称成功但独立验证未通过。
	FailureFalsePositive FailureKind = "false_positive"
	// FailureExcessCost 表示用例成功但成本超过预算。
	FailureExcessCost FailureKind = "excess_cost"
)

var failureKindOrder = []FailureKind{FailureMissed, FailureFalsePositive, FailureExcessCost}

// MutationKind 是候选生成策略。
type MutationKind string

const (
	// MutationRefine 在现有技能基础上按失败摘要补强。
	MutationRefine MutationKind = "refine"
	// MutationCombine 合并两个技能的提纲与标签。
	MutationCombine MutationKind = "combine"
	// MutationDiscover 依据失败摘要提出不依赖父技能正文的新提纲。
	MutationDiscover MutationKind = "discover"
)

// FailureCase 是单条用例的失败记录。
type FailureCase struct {
	CaseID string      `json:"case_id,omitempty"`
	Kind   FailureKind `json:"kind"`
	Detail string      `json:"detail,omitempty"`
	Cost   float64     `json:"cost,omitempty"`
}

// FailureAnalysis 是一次评估后的失败分析，是 SkillMutator 的唯一输入依据。
type FailureAnalysis struct {
	SkillName string        `json:"skill_name"`
	Failures  []FailureCase `json:"failures"`
}

// Counts 返回按失败类型统计的数量；没有出现的类型不会出现在 map 中。
func (a FailureAnalysis) Counts() map[FailureKind]int {
	counts := make(map[FailureKind]int)
	for _, failure := range a.Failures {
		counts[failure.Kind]++
	}
	return counts
}

// Candidate 是由 SkillMutator 生成的候选技能及其生成依据。
type Candidate struct {
	Skill     Skill        `json:"skill"`
	Kind      MutationKind `json:"kind"`
	Rationale string       `json:"rationale"`
}

// SkillMutator 是确定性的候选生成器：不调用 LLM、不访问网络、不使用随机数
// 或当前时间。相同输入与相同技能库总是得到逐字段相同的候选。
//
// 生成的 run.py 只是打印结构化检查清单的确定性脚手架，不执行任何真实探测。
type SkillMutator struct{}

// NewSkillMutator 返回一个无状态的候选生成器。
func NewSkillMutator() *SkillMutator {
	return &SkillMutator{}
}

func validateFailureAnalysis(analysis FailureAnalysis) error {
	if analysis.SkillName != "" {
		if err := ValidateSkillName(analysis.SkillName); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidFailure, err)
		}
	}
	for i, failure := range analysis.Failures {
		switch failure.Kind {
		case FailureMissed, FailureFalsePositive, FailureExcessCost:
		default:
			return fmt.Errorf("%w: failures[%d]: unknown kind %q", ErrInvalidFailure, i, failure.Kind)
		}
		if math.IsNaN(failure.Cost) || math.IsInf(failure.Cost, 0) || failure.Cost < 0 {
			return fmt.Errorf("%w: failures[%d]: cost must be finite and >= 0", ErrInvalidFailure, i)
		}
	}
	return nil
}

func validateMutableSkill(skill Skill) error {
	if err := ValidateSkill(skill); err != nil {
		return err
	}
	if skill.Status == StatusArchived {
		return fmt.Errorf("%w: archived skill %q cannot seed a mutation", ErrInvalidSkill, skill.Name)
	}
	return nil
}

func failureSummary(analysis FailureAnalysis) string {
	counts := analysis.Counts()
	parts := make([]string, 0, len(failureKindOrder))
	for _, kind := range failureKindOrder {
		if counts[kind] > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", kind, counts[kind]))
		}
	}
	if len(parts) == 0 {
		return "none recorded"
	}
	return strings.Join(parts, ", ")
}

func dominantFailure(analysis FailureAnalysis) (FailureKind, bool) {
	counts := analysis.Counts()
	bestKind := FailureKind("")
	bestCount := 0
	for _, kind := range failureKindOrder {
		if counts[kind] > bestCount {
			bestKind, bestCount = kind, counts[kind]
		}
	}
	return bestKind, bestCount > 0
}

func focusTag(kind FailureKind, ok bool) string {
	if !ok {
		return "general"
	}
	switch kind {
	case FailureFalsePositive:
		return "false-positive"
	case FailureExcessCost:
		return "excess-cost"
	default:
		return "missed"
	}
}

func standardGuidance() []string {
	return []string{
		"先收集可核对的证据，再给出结论；缺少证据时标记为未验证。",
		"声明成功前执行独立复核，区分推测与已验证事实。",
		"先做低成本筛选，记录成本与预算，超出预算立即停止。",
	}
}

func failureGuidance(kind FailureKind) string {
	switch kind {
	case FailureFalsePositive:
		return "针对误报（false_positive）：任何肯定结论都必须引用独立复核结果；复核不足时降级为假设。"
	case FailureExcessCost:
		return "针对成本超限（excess_cost）：为每一步设置预算上限，优先执行低成本检查，并记录累计成本。"
	default:
		return "针对漏检（missed）：把问题拆成更小的可验证子问题，为每个子问题写明所需证据与完成标准。"
	}
}

// guidanceLines 返回所有候选共享的检查项：先列通用检查，再按固定顺序列出
// 本次失败分析实际出现的类型，保证内容只由失败类型与数量决定。
func guidanceLines(analysis FailureAnalysis) []string {
	lines := standardGuidance()
	counts := analysis.Counts()
	for _, kind := range failureKindOrder {
		if counts[kind] > 0 {
			lines = append(lines, failureGuidance(kind))
		}
	}
	return lines
}

func discoveryHypothesis(analysis FailureAnalysis) string {
	kind, ok := dominantFailure(analysis)
	if !ok {
		return "在缺少失败样本时，先建立证据、独立复核与成本预算三条基线，再逐步扩展推理步骤。"
	}
	switch kind {
	case FailureFalsePositive:
		return "把“先确认、后声明”作为默认顺序：没有独立复核证据时不做肯定结论，可显著减少误报。"
	case FailureExcessCost:
		return "用预算上限约束探索：优先低成本筛选，只在证据足够时才升级到高成本步骤。"
	default:
		return "把大问题拆成可验证的小问题，并为每个子问题保留证据引用，可减少漏检并提高结论可复核性。"
	}
}

func mergeTags(groups ...[]string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, group := range groups {
		for _, tag := range group {
			if _, exists := seen[tag]; exists {
				continue
			}
			seen[tag] = struct{}{}
			out = append(out, tag)
		}
	}
	return out
}

func shortContentHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:4])
}

// fitSkillNameBase 把优先名称压缩到 64 字节内；超长时保留前缀并附加原文
// 的短哈希，避免不同长名称被截断成同一个名称。
func fitSkillNameBase(preferred string) string {
	if len(preferred) <= maxSkillNameLen {
		return preferred
	}
	hash := shortContentHash(preferred)
	keep := maxSkillNameLen - len(hash) - 1
	prefix := strings.TrimRight(preferred[:keep], "-_")
	if prefix == "" {
		prefix = "skill"
	}
	return prefix + "-" + hash
}

// uniqueSkillName 在 existing 之外生成确定性的唯一技能名：优先使用
// preferred，冲突时依次追加 -2、-3……；超长时保留短哈希以维持唯一性。
func uniqueSkillName(preferred string, existing map[string]struct{}) string {
	base := fitSkillNameBase(preferred)
	if _, exists := existing[base]; !exists {
		return base
	}
	for i := 2; ; i++ {
		suffix := "-" + strconv.Itoa(i)
		body := base
		if len(body)+len(suffix) > maxSkillNameLen {
			hash := shortContentHash(body)
			keep := maxSkillNameLen - len(suffix) - len(hash) - 1
			prefix := strings.TrimRight(body[:keep], "-_")
			if prefix == "" {
				prefix = "skill"
			}
			body = prefix + "-" + hash
		}
		candidate := body + suffix
		if _, exists := existing[candidate]; !exists {
			return candidate
		}
	}
}

func skillNames(skills []Skill) map[string]struct{} {
	names := make(map[string]struct{}, len(skills)+1)
	for _, skill := range skills {
		names[skill.Name] = struct{}{}
	}
	return names
}

func preferredRefineName(base Skill) string {
	return fmt.Sprintf("%s-r%d", base.Name, base.Version+1)
}

func normalizeCombinePair(a, b Skill) (Skill, Skill) {
	if a.Name > b.Name {
		return b, a
	}
	return a, b
}

func preferredCombineName(a, b Skill) string {
	return a.Name + "-plus-" + b.Name
}

func preferredDiscoverName(analysis FailureAnalysis) string {
	kind, ok := dominantFailure(analysis)
	source := analysis.SkillName
	if source == "" {
		source = "skill"
	}
	return "discovered-" + focusTag(kind, ok) + "-" + source
}

// pyString 把字符串编码为 Python 兼容的双引号字面量。JSON 字符串语法是
// Python 字符串语法的子集，因此可安全转义引号、换行与特殊字符。
func pyString(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func renderRunPy(name string, outline []string) string {
	var b strings.Builder
	b.WriteString("#!/usr/bin/env python3\n")
	b.WriteString(`"""Deterministic checklist scaffold generated by core/skill_evolver.

This script only prints a structured reasoning outline. It does not access the
network, spawn processes, or execute probes.
"""
from __future__ import annotations

SKILL_NAME = `)
	b.WriteString(pyString(name))
	b.WriteString("\n\nOUTLINE = [\n")
	for _, item := range outline {
		b.WriteString("    ")
		b.WriteString(pyString(item))
		b.WriteString(",\n")
	}
	b.WriteString(`]


def main() -> int:
    print(f"# {SKILL_NAME}")
    for index, item in enumerate(OUTLINE, start=1):
        print(f"{index}. {item}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
`)
	return b.String()
}

func validateBuiltSkill(skill Skill) (Skill, error) {
	if err := ValidateSkill(skill); err != nil {
		return Skill{}, fmt.Errorf("skill_evolver: generated skill %q is invalid: %w", skill.Name, err)
	}
	return skill, nil
}

func buildRefine(base Skill, analysis FailureAnalysis, name string) (Skill, error) {
	if err := ValidateSkillName(name); err != nil {
		return Skill{}, err
	}
	if name == base.Name {
		return Skill{}, fmt.Errorf("%w: refined skill name must differ from base %q", ErrInvalidSkill, base.Name)
	}
	if base.Version == int(^uint(0)>>1) {
		return Skill{}, fmt.Errorf("%w: skill version overflow", ErrInvalidSkill)
	}
	lines := guidanceLines(analysis)
	summary := failureSummary(analysis)
	source := analysis.SkillName
	if source == "" {
		source = base.Name
	}

	var b strings.Builder
	b.WriteString(strings.TrimSpace(base.Instructions))
	b.WriteString("\n\n## 失败驱动改进（v")
	b.WriteString(strconv.Itoa(base.Version + 1))
	b.WriteString("）\n\n")
	b.WriteString("依据 `")
	b.WriteString(source)
	b.WriteString("` 的失败摘要（")
	b.WriteString(summary)
	b.WriteString("），保留原提纲并追加以下检查：\n\n")
	for _, line := range lines {
		b.WriteString("- ")
		b.WriteString(line)
		b.WriteString("\n")
	}

	return validateBuiltSkill(Skill{
		Name:         name,
		Description:  base.Description + "（基于失败分析细化的推理提纲）",
		Version:      base.Version + 1,
		Status:       StatusShadow,
		Tags:         mergeTags(base.Tags, []string{"evolved", "refined"}),
		Parents:      []string{base.Name},
		Instructions: strings.TrimSpace(b.String()),
		RunPy:        renderRunPy(name, lines),
	})
}

func buildCombine(a, b Skill, analysis FailureAnalysis, name string) (Skill, error) {
	if err := ValidateSkillName(name); err != nil {
		return Skill{}, err
	}
	if name == a.Name || name == b.Name {
		return Skill{}, fmt.Errorf("%w: combined skill name must differ from both parents", ErrInvalidSkill)
	}
	lines := guidanceLines(analysis)
	summary := failureSummary(analysis)
	version := a.Version
	if b.Version > version {
		version = b.Version
	}
	if version == int(^uint(0)>>1) {
		return Skill{}, fmt.Errorf("%w: skill version overflow", ErrInvalidSkill)
	}

	var body strings.Builder
	body.WriteString("# ")
	body.WriteString(name)
	body.WriteString("（组合提纲）\n\n## 父技能 ")
	body.WriteString(a.Name)
	body.WriteString("\n\n")
	body.WriteString(strings.TrimSpace(a.Instructions))
	body.WriteString("\n\n## 父技能 ")
	body.WriteString(b.Name)
	body.WriteString("\n\n")
	body.WriteString(strings.TrimSpace(b.Instructions))
	body.WriteString("\n\n## 失败驱动的合并检查\n\n失败摘要：")
	body.WriteString(summary)
	body.WriteString("。\n\n")
	for _, line := range lines {
		body.WriteString("- ")
		body.WriteString(line)
		body.WriteString("\n")
	}

	return validateBuiltSkill(Skill{
		Name:         name,
		Description:  fmt.Sprintf("组合 %s 与 %s 的推理提纲，并按失败摘要补强检查", a.Name, b.Name),
		Version:      version + 1,
		Status:       StatusShadow,
		Tags:         mergeTags(a.Tags, b.Tags, []string{"evolved", "combined"}),
		Parents:      []string{a.Name, b.Name},
		Instructions: strings.TrimSpace(body.String()),
		RunPy:        renderRunPy(name, lines),
	})
}

func buildDiscover(analysis FailureAnalysis, name string) (Skill, error) {
	if err := ValidateSkillName(name); err != nil {
		return Skill{}, err
	}
	lines := guidanceLines(analysis)
	summary := failureSummary(analysis)
	kind, hasDominant := dominantFailure(analysis)
	source := analysis.SkillName
	if source == "" {
		source = "未知来源技能"
	}

	var body strings.Builder
	body.WriteString("# ")
	body.WriteString(name)
	body.WriteString("\n\n## 发现摘要\n\n")
	body.WriteString("基于 `")
	body.WriteString(source)
	body.WriteString("` 的失败分析（")
	body.WriteString(summary)
	body.WriteString("）提出新的推理提纲，不复用父技能正文。\n\n## 核心假设\n\n")
	body.WriteString(discoveryHypothesis(analysis))
	body.WriteString("\n\n## 推理提纲\n\n")
	for i, line := range lines {
		body.WriteString(strconv.Itoa(i + 1))
		body.WriteString(". ")
		body.WriteString(line)
		body.WriteString("\n")
	}
	body.WriteString("\n## 停止条件\n\n")
	body.WriteString("- 关键结论缺少可核对证据时停止，并标记为未验证。\n")
	body.WriteString("- 成本达到预算上限时停止升级探索。\n")

	return validateBuiltSkill(Skill{
		Name:         name,
		Description:  "基于失败分析发现的新推理提纲（" + summary + "）",
		Version:      1,
		Status:       StatusShadow,
		Tags:         mergeTags([]string{"discovered", "evolved"}, []string{focusTag(kind, hasDominant)}),
		Parents:      []string{},
		Instructions: strings.TrimSpace(body.String()),
		RunPy:        renderRunPy(name, lines),
	})
}

// Refine 基于 base 与失败分析生成一个 refine 影子候选。候选版本号加一、
// 父技能为 base，并追加通用与针对性的检查项。优先名称冲突由调用方处理后
// 可再调用 Generate。
func (m *SkillMutator) Refine(base Skill, analysis FailureAnalysis) (Skill, error) {
	if err := validateMutableSkill(base); err != nil {
		return Skill{}, err
	}
	if err := validateFailureAnalysis(analysis); err != nil {
		return Skill{}, err
	}
	return buildRefine(base, analysis, fitSkillNameBase(preferredRefineName(base)))
}

// Combine 对称地合并两个不同技能：父技能按名称排序，因此 Combine(a,b) 与
// Combine(b,a) 生成完全相同的候选（假设 a、b 名称不同）。
func (m *SkillMutator) Combine(a, b Skill, analysis FailureAnalysis) (Skill, error) {
	if err := validateMutableSkill(a); err != nil {
		return Skill{}, err
	}
	if err := validateMutableSkill(b); err != nil {
		return Skill{}, err
	}
	if a.Name == b.Name {
		return Skill{}, fmt.Errorf("%w: cannot combine skill %q with itself", ErrInvalidSkill, a.Name)
	}
	if err := validateFailureAnalysis(analysis); err != nil {
		return Skill{}, err
	}
	a, b = normalizeCombinePair(a, b)
	return buildCombine(a, b, analysis, fitSkillNameBase(preferredCombineName(a, b)))
}

// Discover 依据失败分析生成一个不继承父技能正文的新候选，并根据 library 中
// 已有名称选择不冲突的名称。
func (m *SkillMutator) Discover(analysis FailureAnalysis, library []Skill) (Skill, error) {
	if err := validateFailureAnalysis(analysis); err != nil {
		return Skill{}, err
	}
	name := uniqueSkillName(preferredDiscoverName(analysis), skillNames(library))
	return buildDiscover(analysis, name)
}

// pickCombinePeer 从 library 中确定性地选择一个可合并的伙伴：跳过 base 自身、
// 归档技能与非法技能，按名称升序取第一个；同名重复时取内容指纹较小者，
// 使结果不依赖 library 的输入顺序。
func pickCombinePeer(baseName string, library []Skill) (Skill, bool) {
	peers := make(map[string]Skill)
	for _, skill := range library {
		if skill.Name == baseName || skill.Status == StatusArchived {
			continue
		}
		if err := ValidateSkill(skill); err != nil {
			continue
		}
		existing, ok := peers[skill.Name]
		if !ok || SkillFingerprint(skill) < SkillFingerprint(existing) {
			peers[skill.Name] = skill
		}
	}
	if len(peers) == 0 {
		return Skill{}, false
	}
	names := make([]string, 0, len(peers))
	for name := range peers {
		names = append(names, name)
	}
	sort.Strings(names)
	return peers[names[0]], true
}

// Generate 依据失败分析一次性生成可用的候选序列：refine、combine（仅当库中
// 有另一个可用技能时）与 discover。没有失败时返回空候选——Stage 2 只在
// 评估发现失败后触发。候选名称会避开 library 中全部已有名称（含归档技能），
// 且三个候选彼此不重名。输入相同则输出逐字段相同。
func (m *SkillMutator) Generate(base Skill, analysis FailureAnalysis, library []Skill) ([]Candidate, error) {
	if err := validateMutableSkill(base); err != nil {
		return nil, err
	}
	if err := validateFailureAnalysis(analysis); err != nil {
		return nil, err
	}
	if analysis.SkillName != "" && analysis.SkillName != base.Name {
		return nil, fmt.Errorf("%w: analysis skill_name %q does not match base %q",
			ErrInvalidFailure, analysis.SkillName, base.Name)
	}
	if len(analysis.Failures) == 0 {
		return []Candidate{}, nil
	}

	existing := skillNames(library)
	existing[base.Name] = struct{}{}
	summary := failureSummary(analysis)
	candidates := make([]Candidate, 0, 3)

	refineName := uniqueSkillName(preferredRefineName(base), existing)
	refine, err := buildRefine(base, analysis, refineName)
	if err != nil {
		return nil, err
	}
	existing[refine.Name] = struct{}{}
	candidates = append(candidates, Candidate{
		Skill:     refine,
		Kind:      MutationRefine,
		Rationale: "基于失败摘要（" + summary + "）细化现有提纲",
	})

	if peer, ok := pickCombinePeer(base.Name, library); ok {
		a, b := normalizeCombinePair(base, peer)
		combineName := uniqueSkillName(preferredCombineName(a, b), existing)
		combined, err := buildCombine(a, b, analysis, combineName)
		if err != nil {
			return nil, err
		}
		existing[combined.Name] = struct{}{}
		candidates = append(candidates, Candidate{
			Skill:     combined,
			Kind:      MutationCombine,
			Rationale: "结合 " + a.Name + " 与 " + b.Name + " 的提纲，并针对失败摘要（" + summary + "）补强",
		})
	}

	discoverName := uniqueSkillName(preferredDiscoverName(analysis), existing)
	discovered, err := buildDiscover(analysis, discoverName)
	if err != nil {
		return nil, err
	}
	existing[discovered.Name] = struct{}{}
	candidates = append(candidates, Candidate{
		Skill:     discovered,
		Kind:      MutationDiscover,
		Rationale: "基于失败摘要（" + summary + "）提出不依赖父技能正文的新提纲",
	})
	return candidates, nil
}
