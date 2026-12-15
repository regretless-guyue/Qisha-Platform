package skill_evolver

import "errors"

// 包级哨兵错误。调用方可通过 errors.Is 判断具体失败原因。
var (
	// ErrInvalidSkillName 表示技能名不满足命名规则。
	ErrInvalidSkillName = errors.New("skill_evolver: invalid skill name")
	// ErrInvalidMetadata 表示 SKILL.md frontmatter 元数据不合法。
	ErrInvalidMetadata = errors.New("skill_evolver: invalid skill metadata")
	// ErrInvalidSkill 表示技能整体校验失败（元数据、正文、run.py 或验证证据）。
	ErrInvalidSkill = errors.New("skill_evolver: invalid skill")
	// ErrSkillNotFound 表示技能库中不存在指定技能。
	ErrSkillNotFound = errors.New("skill_evolver: skill not found")
	// ErrSkillNotPromoted 表示技能存在，但当前状态不允许被模块直接解析使用。
	ErrSkillNotPromoted = errors.New("skill_evolver: skill is not promoted")
	// ErrNoEligibleSkills 表示没有可供 UCB 搜索的技能。
	ErrNoEligibleSkills = errors.New("skill_evolver: no eligible skills")
	// ErrNoOutcomes 表示评测结果为空。
	ErrNoOutcomes = errors.New("skill_evolver: no evaluation outcomes")
	// ErrInvalidOutcome 表示单条评测结果不合法。
	ErrInvalidOutcome = errors.New("skill_evolver: invalid evaluation outcome")
	// ErrInvalidFailure 表示失败分析结构不合法。
	ErrInvalidFailure = errors.New("skill_evolver: invalid failure analysis")
	// ErrInvalidTransition 表示技能状态迁移不合法（例如对 promoted 技能再次晋升）。
	ErrInvalidTransition = errors.New("skill_evolver: invalid skill status transition")
	// ErrConfig 表示构造参数或配置不合法。
	ErrConfig = errors.New("skill_evolver: invalid configuration")
	// ErrContextDone 表示调用方上下文已取消或超时。
	ErrContextDone = errors.New("skill_evolver: context done")
)
