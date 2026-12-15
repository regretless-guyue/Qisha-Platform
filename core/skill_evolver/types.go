package skill_evolver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SkillStatus 描述技能在技能库中的生命周期状态。
type SkillStatus string

const (
	// StatusShadow 表示候选技能：可被实验性评估，但默认不被业务模块解析使用。
	StatusShadow SkillStatus = "shadow"
	// StatusPromoted 表示已通过验证并携带证据的正式技能。
	StatusPromoted SkillStatus = "promoted"
	// StatusArchived 表示归档技能：保留用于审计，不参与搜索或解析使用。
	StatusArchived SkillStatus = "archived"
)

// Valid 报告状态是否为已定义的生命周期状态。
func (s SkillStatus) Valid() bool {
	switch s {
	case StatusShadow, StatusPromoted, StatusArchived:
		return true
	default:
		return false
	}
}

const (
	skillDocFileName  = "SKILL.md"
	runPyFileName     = "run.py"
	evidenceFileName  = "evidence.json"
	maxSkillNameLen   = 64
	maxSkillTagLen    = 32
	skillNameRuleText = "^[a-z0-9][a-z0-9_-]{0,63}$"
	tagNameRuleText   = "^[a-z0-9][a-z0-9_-]{0,31}$"
)

var (
	skillNamePattern = regexp.MustCompile(skillNameRuleText)
	skillTagPattern  = regexp.MustCompile(tagNameRuleText)
)

// Skill 是一个自包含的可进化技能。
//
// Instructions 是 SKILL.md 去掉 frontmatter 后的 Markdown 正文；RunPy 是
// 同目录 run.py 的源码。Validation 仅保存晋升时产生的验证证据，由
// SkillPromoter 写入并在文件系统技能库中以 evidence.json 持久化。
type Skill struct {
	Name         string              `json:"name"`
	Description  string              `json:"description"`
	Version      int                 `json:"version"`
	Status       SkillStatus         `json:"status"`
	Tags         []string            `json:"tags"`
	Parents      []string            `json:"parents"`
	Instructions string              `json:"instructions"`
	RunPy        string              `json:"run_py"`
	Validation   *ValidationEvidence `json:"validation,omitempty"`
}

// ValidateSkillName 校验技能名：1-64 位小写字母、数字、连字符或下划线，
// 且必须以小写字母或数字开头。该规则同时阻止路径分隔符与 ".." 穿越。
func ValidateSkillName(name string) error {
	if !skillNamePattern.MatchString(name) {
		return fmt.Errorf("%w: %q does not match %s", ErrInvalidSkillName, name, skillNameRuleText)
	}
	return nil
}

func invalidMetadataf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrInvalidSkill, ErrInvalidMetadata, fmt.Sprintf(format, args...))
}

// validateMetadata 校验 frontmatter 可承载的元数据字段，不校验正文与 run.py。
func validateMetadata(s Skill) error {
	if err := ValidateSkillName(s.Name); err != nil {
		return fmt.Errorf("%w: %w: %w", ErrInvalidSkill, ErrInvalidMetadata, err)
	}
	if !utf8.ValidString(s.Description) {
		return invalidMetadataf("description must be valid UTF-8")
	}
	if strings.TrimSpace(s.Description) == "" {
		return invalidMetadataf("description is required")
	}
	if strings.ContainsAny(s.Description, "\r\n") {
		return invalidMetadataf("description must be a single line")
	}
	if s.Version < 1 {
		return invalidMetadataf("version must be >= 1")
	}
	if !s.Status.Valid() {
		return invalidMetadataf("status %q is not one of shadow, promoted, archived", s.Status)
	}

	seenTags := make(map[string]struct{}, len(s.Tags))
	for _, tag := range s.Tags {
		if !skillTagPattern.MatchString(tag) {
			return invalidMetadataf("tag %q does not match %s", tag, tagNameRuleText)
		}
		if _, exists := seenTags[tag]; exists {
			return invalidMetadataf("duplicate tag %q", tag)
		}
		seenTags[tag] = struct{}{}
	}

	seenParents := make(map[string]struct{}, len(s.Parents))
	for _, parent := range s.Parents {
		if err := ValidateSkillName(parent); err != nil {
			return fmt.Errorf("%w: %w: parent: %w", ErrInvalidSkill, ErrInvalidMetadata, err)
		}
		if parent == s.Name {
			return invalidMetadataf("skill %q cannot be its own parent", s.Name)
		}
		if _, exists := seenParents[parent]; exists {
			return invalidMetadataf("duplicate parent %q", parent)
		}
		seenParents[parent] = struct{}{}
	}
	return nil
}

// ValidateSkill 校验技能的整体不变量：
//   - 元数据、非空 Instructions 与非空 RunPy；
//   - 若带 Validation，其技能名、版本、内容指纹和阈值证据必须与技能一致；
//   - promoted 技能必须携带通过校验的验证证据。
func ValidateSkill(s Skill) error {
	if err := validateMetadata(s); err != nil {
		return err
	}
	if !utf8.ValidString(s.Instructions) {
		return fmt.Errorf("%w: instructions must be valid UTF-8", ErrInvalidSkill)
	}
	if strings.TrimSpace(s.Instructions) == "" {
		return fmt.Errorf("%w: instructions are required", ErrInvalidSkill)
	}
	if !utf8.ValidString(s.RunPy) {
		return fmt.Errorf("%w: run.py must be valid UTF-8", ErrInvalidSkill)
	}
	if strings.TrimSpace(s.RunPy) == "" {
		return fmt.Errorf("%w: run.py is required", ErrInvalidSkill)
	}
	if s.Validation != nil {
		if err := validateEvidence(s); err != nil {
			return err
		}
	}
	if s.Status == StatusPromoted {
		if s.Validation == nil {
			return fmt.Errorf("%w: promoted skill %q requires validation evidence", ErrInvalidSkill, s.Name)
		}
		if !s.Validation.Passed {
			return fmt.Errorf("%w: promoted skill %q must reference passed validation evidence", ErrInvalidSkill, s.Name)
		}
	}
	return nil
}

func validateEvidence(s Skill) error {
	v := s.Validation
	if v == nil {
		return nil
	}
	if v.SkillName != s.Name {
		return fmt.Errorf("%w: evidence skill_name %q does not match %q", ErrInvalidSkill, v.SkillName, s.Name)
	}
	if v.SkillVersion != s.Version {
		return fmt.Errorf("%w: evidence skill_version %d does not match %d", ErrInvalidSkill, v.SkillVersion, s.Version)
	}
	if v.Fingerprint != SkillFingerprint(s) {
		return fmt.Errorf("%w: evidence fingerprint does not match skill content", ErrInvalidSkill)
	}
	if err := validatePromotionConfig(v.Thresholds); err != nil {
		return fmt.Errorf("%w: evidence thresholds: %w", ErrInvalidSkill, err)
	}
	if err := validateTrialOutcomes(v.Trials); err != nil {
		return fmt.Errorf("%w: evidence trials: %w", ErrInvalidSkill, err)
	}
	if v.Passed {
		if len(v.Reasons) != 0 {
			return fmt.Errorf("%w: passed evidence must not contain failure reasons", ErrInvalidSkill)
		}
		if failures := thresholdFailures(v.Score, v.Thresholds); len(failures) != 0 {
			return fmt.Errorf("%w: evidence marked passed but thresholds are not met: %s", ErrInvalidSkill, strings.Join(failures, "; "))
		}
	} else if len(v.Reasons) == 0 {
		return fmt.Errorf("%w: failed evidence must contain at least one reason", ErrInvalidSkill)
	}
	return nil
}

// SkillFingerprint 返回技能内容的确定性 SHA-256 指纹（格式为 "sha256:<hex>"）。
// 指纹覆盖名称、描述、版本、标签、父技能、Instructions 与 RunPy，不包含
// Status 与 Validation，因此影子技能晋升时内容指纹保持不变。
func SkillFingerprint(s Skill) string {
	payload := struct {
		Name         string   `json:"name"`
		Description  string   `json:"description"`
		Version      int      `json:"version"`
		Tags         []string `json:"tags"`
		Parents      []string `json:"parents"`
		Instructions string   `json:"instructions"`
		RunPy        string   `json:"run_py"`
	}{
		Name:         s.Name,
		Description:  s.Description,
		Version:      s.Version,
		Tags:         canonicalStrings(s.Tags),
		Parents:      canonicalStrings(s.Parents),
		Instructions: s.Instructions,
		RunPy:        s.RunPy,
	}
	// 该结构只含字符串、整数与字符串切片，Marshal 不会失败。
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func canonicalStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return append([]string(nil), in...)
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneTrialOutcomes(in []TrialOutcome) []TrialOutcome {
	if in == nil {
		return nil
	}
	out := make([]TrialOutcome, len(in))
	copy(out, in)
	return out
}

func cloneValidation(in *ValidationEvidence) *ValidationEvidence {
	if in == nil {
		return nil
	}
	out := *in
	out.Reasons = cloneStrings(in.Reasons)
	out.Trials = cloneTrialOutcomes(in.Trials)
	return &out
}

// cloneSkill 深拷贝技能，避免调用方通过切片或证据指针改写技能库内部状态。
func cloneSkill(s Skill) Skill {
	out := s
	out.Tags = cloneStrings(s.Tags)
	out.Parents = cloneStrings(s.Parents)
	out.Validation = cloneValidation(s.Validation)
	return out
}
