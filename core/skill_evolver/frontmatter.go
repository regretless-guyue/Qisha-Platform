package skill_evolver

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// renderSkillDocument 把技能元数据与正文渲染为 SKILL.md。
//
// frontmatter 只使用本文件与 parseSkillDocument 都能确定性读写的 YAML
// 子集：标量 key: value、双引号转义字符串、块列表或行内列表。description
// 始终双引号转义，避免冒号、引号等字符破坏元数据边界。
func renderSkillDocument(s Skill) ([]byte, error) {
	if err := validateMetadata(s); err != nil {
		return nil, err
	}
	if strings.TrimSpace(s.Instructions) == "" {
		return nil, fmt.Errorf("%w: instructions are required", ErrInvalidSkill)
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: ")
	b.WriteString(s.Name)
	b.WriteString("\ndescription: ")
	b.WriteString(strconv.Quote(s.Description))
	b.WriteString("\nversion: ")
	b.WriteString(strconv.Itoa(s.Version))
	b.WriteString("\nstatus: ")
	b.WriteString(string(s.Status))
	b.WriteString("\n")
	writeFrontmatterList(&b, "tags", s.Tags)
	writeFrontmatterList(&b, "parents", s.Parents)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(s.Instructions))
	b.WriteString("\n")
	return []byte(b.String()), nil
}

func writeFrontmatterList(b *strings.Builder, key string, items []string) {
	if len(items) == 0 {
		fmt.Fprintf(b, "%s: []\n", key)
		return
	}
	fmt.Fprintf(b, "%s:\n", key)
	for _, item := range items {
		// 标签与父技能名均经过 validateMetadata 校验，不含空白或控制字符。
		fmt.Fprintf(b, "  - %s\n", item)
	}
}

// parseSkillDocument 解析 SKILL.md，返回不含 RunPy 与 Validation 的技能。
func parseSkillDocument(data []byte) (Skill, error) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return Skill{}, invalidMetadataf("missing opening frontmatter delimiter '---'")
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return Skill{}, invalidMetadataf("missing closing frontmatter delimiter '---'")
	}

	skill := Skill{Tags: []string{}, Parents: []string{}}
	seen := make(map[string]bool, 6)
	currentList := ""

	for i := 1; i < end; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if currentList != "" && (trimmed == "-" || strings.HasPrefix(trimmed, "- ")) {
			rawItem := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			if rawItem == "" {
				return Skill{}, invalidMetadataf("empty item in %s list", currentList)
			}
			item, err := parseScalar(rawItem)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid %s list item %q: %v", currentList, rawItem, err)
			}
			if currentList == "tags" {
				skill.Tags = append(skill.Tags, item)
			} else {
				skill.Parents = append(skill.Parents, item)
			}
			continue
		}

		currentList = ""
		idx := strings.Index(trimmed, ":")
		if idx <= 0 {
			return Skill{}, invalidMetadataf("malformed frontmatter line %q", trimmed)
		}
		key := strings.TrimSpace(trimmed[:idx])
		rawValue := strings.TrimSpace(trimmed[idx+1:])
		if key == "" {
			return Skill{}, invalidMetadataf("empty frontmatter key in line %q", trimmed)
		}
		if seen[key] {
			return Skill{}, invalidMetadataf("duplicate frontmatter key %q", key)
		}
		seen[key] = true

		switch key {
		case "name":
			value, err := parseScalar(rawValue)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid name value: %v", err)
			}
			skill.Name = value
		case "description":
			value, err := parseScalar(rawValue)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid description value: %v", err)
			}
			skill.Description = value
		case "version":
			value, err := parseScalar(rawValue)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid version value: %v", err)
			}
			n, err := strconv.Atoi(value)
			if err != nil {
				return Skill{}, invalidMetadataf("version %q is not an integer", value)
			}
			skill.Version = n
		case "status":
			value, err := parseScalar(rawValue)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid status value: %v", err)
			}
			skill.Status = SkillStatus(value)
		case "tags", "parents":
			if rawValue == "" {
				currentList = key
				continue
			}
			items, err := parseInlineList(rawValue)
			if err != nil {
				return Skill{}, invalidMetadataf("invalid %s list: %v", key, err)
			}
			if key == "tags" {
				skill.Tags = items
			} else {
				skill.Parents = items
			}
		default:
			return Skill{}, invalidMetadataf("unknown frontmatter key %q", key)
		}
	}

	for _, required := range []string{"name", "description", "version", "status"} {
		if !seen[required] {
			return Skill{}, invalidMetadataf("missing required frontmatter key %q", required)
		}
	}
	body := strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	if body == "" {
		return Skill{}, invalidMetadataf("SKILL.md body is empty")
	}
	skill.Instructions = body
	if err := validateMetadata(skill); err != nil {
		return Skill{}, err
	}
	return skill, nil
}

// parseScalar 支持未加引号标量、双引号字符串（Go 风格转义）与 YAML 单引号
// 字符串（内部两个单引号表示一个单引号）。
func parseScalar(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	switch raw[0] {
	case '"':
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return "", fmt.Errorf("unterminated double-quoted string")
		}
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", fmt.Errorf("invalid double-quoted string: %w", err)
		}
		return value, nil
	case '\'':
		if len(raw) < 2 || raw[len(raw)-1] != '\'' {
			return "", fmt.Errorf("unterminated single-quoted string")
		}
		inner := raw[1 : len(raw)-1]
		return strings.ReplaceAll(inner, "''", "'"), nil
	default:
		if raw[0] == '[' || raw[0] == ']' || raw[0] == '{' || raw[0] == '}' {
			return "", fmt.Errorf("reserved YAML character at start of scalar")
		}
		return raw, nil
	}
}

func parseInlineList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return nil, fmt.Errorf("expected [a, b] list syntax")
	}
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return []string{}, nil
	}
	parts, err := splitFlowItems(inner)
	if err != nil {
		return nil, err
	}
	items := make([]string, 0, len(parts))
	for _, part := range parts {
		value, err := parseScalar(part)
		if err != nil {
			return nil, fmt.Errorf("invalid item %q: %w", part, err)
		}
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("empty list item")
		}
		items = append(items, value)
	}
	return items, nil
}

// splitFlowItems 按引号外的逗号切分行内列表。
func splitFlowItems(s string) ([]string, error) {
	var (
		parts   []string
		buf     strings.Builder
		quote   rune
		escaped bool
	)
	flush := func() error {
		item := strings.TrimSpace(buf.String())
		buf.Reset()
		if item == "" {
			return fmt.Errorf("empty list item")
		}
		parts = append(parts, item)
		return nil
	}
	for _, r := range s {
		if escaped {
			buf.WriteRune(r)
			escaped = false
			continue
		}
		if quote != 0 {
			buf.WriteRune(r)
			if quote == '"' && r == '\\' {
				escaped = true
			} else if r == quote {
				quote = 0
			}
			continue
		}
		switch {
		case r == '"' || r == '\'':
			quote = r
			buf.WriteRune(r)
		case r == ',':
			if err := flush(); err != nil {
				return nil, err
			}
		case unicode.IsControl(r):
			return nil, fmt.Errorf("control character in list")
		default:
			buf.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quoted list item")
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return parts, nil
}
