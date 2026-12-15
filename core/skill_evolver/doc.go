// Package skill_evolver 实现 Qisha-Platform 的技能自进化闭环。
//
// 借鉴 JailbreakSkill 的两阶段思路：
//   - Stage 1：用 UCB 在技能库中选择要评估的技能；
//   - Stage 2：对评估失败做确定性分析，生成 refine / combine / discover 候选，
//     经 SkillEvaluator 评估后写回技能库，并由 SkillPromoter 在阈值与验证证据
//     均满足时将 shadow 技能晋升为 promoted。
//
// 一个技能由 SKILL.md（YAML frontmatter + 正文）与同目录的 run.py 封装。
// 本包只负责存储、解析、验证、评估编排与晋升，不执行 run.py，也不访问网络。
// 评测所需的 TrialOutcome 由调用方或内置的确定性 HeuristicTrialRunner 提供。
package skill_evolver
