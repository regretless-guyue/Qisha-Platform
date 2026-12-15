package skill_evolver

import (
	"fmt"
	"math"
	"sort"
	"sync"
)

// Selection 是一次 UCB 选择的完整结果，便于报告与复现。
type Selection struct {
	Name       string      `json:"name"`
	Status     SkillStatus `json:"status"`
	Score      float64     `json:"ucb_score"`
	MeanReward float64     `json:"mean_reward"`
	Pulls      int         `json:"pulls"`
}

// ArmStats 返回某个技能臂的历史统计（奖励在 [0,1] 内）。
type ArmStats struct {
	Name        string  `json:"name"`
	Pulls       int     `json:"pulls"`
	TotalReward float64 `json:"total_reward"`
	MeanReward  float64 `json:"mean_reward"`
}

// UCBSelector 实现确定性 UCB1 技能搜索。
//
// 每个技能臂维护被选择次数与累计奖励。奖励在 Update 时被截断到 [0,1]，
// 以符合 UCB1 的有界奖励假设。未评估过的臂优先于已评估过的臂（同分时按
// 技能名升序），保证探索不会因已评估臂的高均值而饿死。
//
// UCB 分数：
//
//	未评估臂：1 + c*sqrt(ln(N+1))       （乐观上界，N 为候选臂总拉动次数）
//	已评估臂：mean + c*sqrt(ln(N+1)/n)
//
// c 为 Exploration。相同输入与相同更新序列一定产生相同选择。
type UCBSelector struct {
	exploration  float64
	promotedOnly bool

	mu    sync.RWMutex
	stats map[string]*armStat
}

type armStat struct {
	pulls       int
	totalReward float64
}

// NewUCBSelector 构造选择器。exploration 必须为有限正数；promotedOnly 为
// true 时只考虑 promoted 技能，否则把 shadow 也作为可评估候选（这只用于
// 进化搜索/评估，不等同于业务模块可以解析 shadow 技能）。archived 永不参与。
func NewUCBSelector(exploration float64, promotedOnly bool) (*UCBSelector, error) {
	if math.IsNaN(exploration) || math.IsInf(exploration, 0) || exploration <= 0 {
		return nil, fmt.Errorf("%w: UCB exploration must be a finite positive number", ErrConfig)
	}
	return &UCBSelector{
		exploration:  exploration,
		promotedOnly: promotedOnly,
		stats:        make(map[string]*armStat),
	}, nil
}

// eligible 报告技能是否参与搜索。选择器负责过滤，调用方可直接传入库全量列表。
func (s *UCBSelector) eligible(skill Skill) bool {
	switch skill.Status {
	case StatusPromoted:
		return true
	case StatusShadow:
		return !s.promotedOnly
	default:
		return false
	}
}

// Select 根据当前统计从 skills 中选出 UCB 分数最高的技能。
// 输入顺序不影响结果；同名技能只计一次。无可用技能时返回 ErrNoEligibleSkills。
func (s *UCBSelector) Select(skills []Skill) (Selection, error) {
	if s == nil {
		return Selection{}, fmt.Errorf("%w: UCB selector is nil", ErrConfig)
	}

	unique := make(map[string]Skill, len(skills))
	for _, skill := range skills {
		if !s.eligible(skill) {
			continue
		}
		if _, exists := unique[skill.Name]; !exists {
			unique[skill.Name] = skill
		}
	}
	if len(unique) == 0 {
		return Selection{}, ErrNoEligibleSkills
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	totalPulls := 0
	for name := range unique {
		if st, ok := s.stats[name]; ok {
			totalPulls += st.pulls
		}
	}
	logTerm := math.Log(float64(totalPulls + 1))

	selections := make([]Selection, 0, len(unique))
	for name, skill := range unique {
		sel := Selection{Name: name, Status: skill.Status}
		if st, ok := s.stats[name]; ok && st.pulls > 0 {
			sel.Pulls = st.pulls
			sel.MeanReward = st.totalReward / float64(st.pulls)
			sel.Score = sel.MeanReward + s.exploration*math.Sqrt(logTerm/float64(st.pulls))
		} else {
			// 乐观上界；评分仅在 [0,1] 奖励下有界，且未评估臂在排序时仍优先。
			sel.Score = 1 + s.exploration*math.Sqrt(logTerm)
		}
		selections = append(selections, sel)
	}

	sort.Slice(selections, func(i, j int) bool {
		a, b := selections[i], selections[j]
		aUntried, bUntried := a.Pulls == 0, b.Pulls == 0
		if aUntried != bUntried {
			return aUntried
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Name < b.Name
	})
	return selections[0], nil
}

// Update 记录一次被选中技能的实际奖励。reward 必须有限；它会被截断到
// [0,1]。name 必须是合法的技能名。
func (s *UCBSelector) Update(name string, reward float64) error {
	if s == nil {
		return fmt.Errorf("%w: UCB selector is nil", ErrConfig)
	}
	if err := ValidateSkillName(name); err != nil {
		return err
	}
	if math.IsNaN(reward) || math.IsInf(reward, 0) {
		return fmt.Errorf("%w: reward must be finite", ErrConfig)
	}
	if reward < 0 {
		reward = 0
	}
	if reward > 1 {
		reward = 1
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.stats[name]
	if !ok {
		st = &armStat{}
		s.stats[name] = st
	}
	st.pulls++
	st.totalReward += reward
	return nil
}

// Stats 返回某个技能臂的统计快照；第二个返回值表示该技能是否被更新过。
func (s *UCBSelector) Stats(name string) (ArmStats, bool) {
	if s == nil {
		return ArmStats{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.stats[name]
	if !ok {
		return ArmStats{}, false
	}
	out := ArmStats{
		Name:        name,
		Pulls:       st.pulls,
		TotalReward: st.totalReward,
	}
	if st.pulls > 0 {
		out.MeanReward = st.totalReward / float64(st.pulls)
	}
	return out, true
}

// Arms 按名称升序返回全部臂统计。
func (s *UCBSelector) Arms() []ArmStats {
	if s == nil {
		return []ArmStats{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.stats))
	for name := range s.stats {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ArmStats, 0, len(names))
	for _, name := range names {
		st := s.stats[name]
		arm := ArmStats{Name: name, Pulls: st.pulls, TotalReward: st.totalReward}
		if st.pulls > 0 {
			arm.MeanReward = st.totalReward / float64(st.pulls)
		}
		out = append(out, arm)
	}
	return out
}
