package skill_evolver

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ResolveOption 调整 Resolve 的解析策略。
type ResolveOption func(*resolveConfig)

type resolveConfig struct {
	allowShadow bool
}

// AllowShadow 显式允许 Resolve 在技能尚未晋升时回退到 shadow 版本。
// 不传该选项时 Resolve 只返回 promoted 技能。
func AllowShadow() ResolveOption {
	return func(c *resolveConfig) {
		c.allowShadow = true
	}
}

// SkillProvider 是业务模块使用技能前应依赖的最小只读接口。
// 模块通过 Resolve 查询技能库，默认只能拿到 promoted 技能；只有在调用方
// 显式传入 AllowShadow() 时才允许拿到 shadow 技能，archived 永不被解析。
type SkillProvider interface {
	Resolve(name string, opts ...ResolveOption) (Skill, error)
}

// SkillStore 是支持内存与文件系统两种后端的技能库。
//
// root 为空时仅保存在内存；root 非空时每个技能对应 root/<name>/ 目录，内含
// SKILL.md、run.py，以及晋升后写出的 evidence.json。所有读写都返回深拷贝，
// 保证调用方修改返回值不会污染库内状态。
type SkillStore struct {
	root   string
	mu     sync.RWMutex
	skills map[string]Skill
}

var _ SkillProvider = (*SkillStore)(nil)

// NewMemorySkillStore 创建一个纯内存技能库（不接触文件系统）。
func NewMemorySkillStore() *SkillStore {
	return &SkillStore{skills: make(map[string]Skill)}
}

// NewSkillStore 打开或初始化技能库。root 为空字符串时等价于
// NewMemorySkillStore；非空时会创建目录并加载其下所有技能目录，任何目录
// 内容非法都会返回错误，避免带着损坏的技能库继续运行。
func NewSkillStore(root string) (*SkillStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return NewMemorySkillStore(), nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("skill_evolver: create skill store %q: %w", root, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("skill_evolver: read skill store %q: %w", root, err)
	}
	store := &SkillStore{root: root, skills: make(map[string]Skill)}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			// 普通文件（如 README.md）与隐藏目录不属于技能。
			continue
		}
		name := entry.Name()
		if err := ValidateSkillName(name); err != nil {
			return nil, fmt.Errorf("skill_evolver: load directory %q: %w", name, err)
		}
		skill, err := readSkillDir(filepath.Join(root, name), name)
		if err != nil {
			return nil, fmt.Errorf("skill_evolver: load skill %q: %w", name, err)
		}
		store.skills[skill.Name] = skill
	}
	return store, nil
}

func readSkillDir(dir, expectedName string) (Skill, error) {
	doc, err := os.ReadFile(filepath.Join(dir, skillDocFileName))
	if err != nil {
		return Skill{}, fmt.Errorf("read %s: %w", skillDocFileName, err)
	}
	skill, err := parseSkillDocument(doc)
	if err != nil {
		return Skill{}, err
	}
	if skill.Name != expectedName {
		return Skill{}, fmt.Errorf("%w: SKILL.md name %q does not match directory %q",
			ErrInvalidMetadata, skill.Name, expectedName)
	}
	runPy, err := os.ReadFile(filepath.Join(dir, runPyFileName))
	if err != nil {
		return Skill{}, fmt.Errorf("read %s: %w", runPyFileName, err)
	}
	skill.RunPy = string(runPy)

	evidencePath := filepath.Join(dir, evidenceFileName)
	evidenceRaw, err := os.ReadFile(evidencePath)
	switch {
	case err == nil:
		var evidence ValidationEvidence
		if err := json.Unmarshal(evidenceRaw, &evidence); err != nil {
			return Skill{}, fmt.Errorf("decode %s: %w", evidenceFileName, err)
		}
		skill.Validation = &evidence
	case errors.Is(err, os.ErrNotExist):
		// 未晋升的 shadow 技能没有证据文件。
	default:
		return Skill{}, fmt.Errorf("read %s: %w", evidenceFileName, err)
	}
	if err := ValidateSkill(skill); err != nil {
		return Skill{}, err
	}
	return skill, nil
}

// Save 校验并保存技能。文件系统模式下会原子写入 SKILL.md、run.py，并在
// 有 Validation 时写入 evidence.json（没有则移除旧的 evidence.json）。
// 只有全部文件写成功后，内存索引才会更新。
func (s *SkillStore) Save(skill Skill) error {
	if s == nil {
		return fmt.Errorf("%w: skill store is nil", ErrConfig)
	}
	if err := ValidateSkill(skill); err != nil {
		return err
	}
	toStore := cloneSkill(skill)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root != "" {
		if err := writeSkillDir(s.root, toStore); err != nil {
			return err
		}
	}
	if s.skills == nil {
		s.skills = make(map[string]Skill)
	}
	s.skills[toStore.Name] = cloneSkill(toStore)
	return nil
}

func writeSkillDir(root string, skill Skill) error {
	doc, err := renderSkillDocument(skill)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, skill.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("skill_evolver: create skill dir %q: %w", dir, err)
	}

	var evidenceData []byte
	if skill.Validation != nil {
		evidenceData, err = json.MarshalIndent(skill.Validation, "", "  ")
		if err != nil {
			return fmt.Errorf("skill_evolver: encode evidence for %q: %w", skill.Name, err)
		}
		evidenceData = append(evidenceData, '\n')
	}

	if err := writeFileAtomic(filepath.Join(dir, skillDocFileName), doc, 0o644); err != nil {
		return fmt.Errorf("skill_evolver: write %s for %q: %w", skillDocFileName, skill.Name, err)
	}
	if err := writeFileAtomic(filepath.Join(dir, runPyFileName), []byte(skill.RunPy), 0o644); err != nil {
		return fmt.Errorf("skill_evolver: write %s for %q: %w", runPyFileName, skill.Name, err)
	}
	evidencePath := filepath.Join(dir, evidenceFileName)
	if skill.Validation != nil {
		if err := writeFileAtomic(evidencePath, evidenceData, 0o644); err != nil {
			return fmt.Errorf("skill_evolver: write %s for %q: %w", evidenceFileName, skill.Name, err)
		}
	} else if err := os.Remove(evidencePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("skill_evolver: remove stale %s for %q: %w", evidenceFileName, skill.Name, err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".skill-evolver-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Get 返回指定技能的深拷贝，不限制状态。名称非法时返回 ErrInvalidSkillName，
// 不存在时返回 ErrSkillNotFound。
func (s *SkillStore) Get(name string) (Skill, error) {
	if s == nil {
		return Skill{}, fmt.Errorf("%w: skill store is nil", ErrConfig)
	}
	if err := ValidateSkillName(name); err != nil {
		return Skill{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	skill, ok := s.skills[name]
	if !ok {
		return Skill{}, fmt.Errorf("%w: %q", ErrSkillNotFound, name)
	}
	return cloneSkill(skill), nil
}

// List 按名称升序返回所有技能的深拷贝。
func (s *SkillStore) List() []Skill {
	if s == nil {
		return []Skill{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.skills))
	for name := range s.skills {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]Skill, 0, len(names))
	for _, name := range names {
		out = append(out, cloneSkill(s.skills[name]))
	}
	return out
}

// Resolve 供业务模块查询一个可用的技能。
//
// 返回值优先级与约束：
//   - promoted：始终返回；
//   - shadow：仅当调用方显式传入 AllowShadow() 时返回，否则返回
//     ErrSkillNotPromoted；
//   - archived：始终返回 ErrSkillNotPromoted；
//   - 不存在：ErrSkillNotFound。
func (s *SkillStore) Resolve(name string, opts ...ResolveOption) (Skill, error) {
	skill, err := s.Get(name)
	if err != nil {
		return Skill{}, err
	}
	cfg := resolveConfig{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	switch skill.Status {
	case StatusPromoted:
		return skill, nil
	case StatusShadow:
		if cfg.allowShadow {
			return skill, nil
		}
		return Skill{}, fmt.Errorf("%w: %q is shadow; shadow fallback was not explicitly allowed", ErrSkillNotPromoted, name)
	default:
		return Skill{}, fmt.Errorf("%w: %q has status %q", ErrSkillNotPromoted, name, skill.Status)
	}
}
