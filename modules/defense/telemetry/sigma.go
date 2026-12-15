package telemetry

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// SigmaRule is a practical subset of the Sigma detection format. It supports
// selections composed of field/value maps and conditions using and/or/not,
// parentheses, and "all of" / "1 of" selection-name patterns.
type SigmaRule struct {
	Title       string
	ID          string
	Description string
	Level       string
	Status      string
	Logsource   map[string]string
	Condition   string
	Selections  map[string]any
	expr        sigmaExpr
}

type sigmaDoc struct {
	Title       string            `yaml:"title"`
	ID          string            `yaml:"id"`
	Description string            `yaml:"description"`
	Level       string            `yaml:"level"`
	Status      string            `yaml:"status"`
	Logsource   map[string]string `yaml:"logsource"`
	Detection   map[string]any    `yaml:"detection"`
}

func ParseSigma(data []byte) (*SigmaRule, error) {
	var doc sigmaDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse sigma yaml: %w", err)
	}
	if strings.TrimSpace(doc.Title) == "" {
		return nil, errors.New("sigma rule: title is required")
	}
	selections := make(map[string]any)
	condition := ""
	for key, value := range doc.Detection {
		if strings.EqualFold(key, "condition") {
			condition = strings.TrimSpace(fmt.Sprint(value))
			continue
		}
		if strings.EqualFold(key, "timeframe") {
			continue
		}
		selections[key] = value
	}
	if len(selections) == 0 {
		return nil, errors.New("sigma rule: at least one selection is required")
	}
	if condition == "" {
		condition = "all of them"
	}
	expr, err := parseSigmaCondition(condition)
	if err != nil {
		return nil, err
	}
	return &SigmaRule{
		Title:       doc.Title,
		ID:          doc.ID,
		Description: doc.Description,
		Level:       doc.Level,
		Status:      doc.Status,
		Logsource:   doc.Logsource,
		Condition:   condition,
		Selections:  selections,
		expr:        expr,
	}, nil
}

func (r *SigmaRule) Match(fields map[string]any) (bool, error) {
	if r == nil || r.expr == nil {
		return false, errors.New("sigma rule is not compiled")
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return r.expr.eval(fields, r.Selections), nil
}

type sigmaExpr interface {
	eval(fields map[string]any, selections map[string]any) bool
}

type selectionExpr struct{ name string }

func (e selectionExpr) eval(fields map[string]any, selections map[string]any) bool {
	value, ok := selections[e.name]
	if !ok {
		value, ok = selections[strings.ToLower(e.name)]
	}
	if !ok {
		for key, candidate := range selections {
			if strings.EqualFold(key, e.name) {
				value, ok = candidate, true
				break
			}
		}
	}
	return ok && matchSigmaSelection(value, fields)
}

type groupExpr struct {
	quantifier string
	pattern    string
}

func (e groupExpr) eval(fields map[string]any, selections map[string]any) bool {
	names := make([]string, 0, len(selections))
	for name := range selections {
		if e.pattern == "them" || e.pattern == "*" {
			names = append(names, name)
			continue
		}
		if matched, err := path.Match(e.pattern, name); err == nil && matched {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return false
	}
	if e.quantifier == "all" {
		for _, name := range names {
			if !matchSigmaSelection(selections[name], fields) {
				return false
			}
		}
		return true
	}
	for _, name := range names {
		if matchSigmaSelection(selections[name], fields) {
			return true
		}
	}
	return false
}

type notExpr struct{ child sigmaExpr }

func (e notExpr) eval(fields map[string]any, selections map[string]any) bool {
	return !e.child.eval(fields, selections)
}

type andExpr struct{ left, right sigmaExpr }

func (e andExpr) eval(fields map[string]any, selections map[string]any) bool {
	return e.left.eval(fields, selections) && e.right.eval(fields, selections)
}

type orExpr struct{ left, right sigmaExpr }

func (e orExpr) eval(fields map[string]any, selections map[string]any) bool {
	return e.left.eval(fields, selections) || e.right.eval(fields, selections)
}

func parseSigmaCondition(condition string) (sigmaExpr, error) {
	tokens, err := tokenizeSigma(condition)
	if err != nil {
		return nil, err
	}
	parser := &sigmaParser{tokens: tokens}
	expr, err := parser.parseOr()
	if err != nil {
		return nil, err
	}
	if parser.pos != len(parser.tokens) {
		return nil, fmt.Errorf("sigma condition: unexpected token %q", parser.tokens[parser.pos])
	}
	return expr, nil
}

func tokenizeSigma(input string) ([]string, error) {
	var tokens []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			tokens = append(tokens, current.String())
			current.Reset()
		}
	}
	for _, r := range input {
		switch {
		case r == '(' || r == ')':
			flush()
			tokens = append(tokens, string(r))
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '*' || r == '?' || r == '-' || r == '.' || r == ':':
			current.WriteRune(r)
		default:
			return nil, fmt.Errorf("sigma condition: unsupported character %q", r)
		}
	}
	flush()
	if len(tokens) == 0 {
		return nil, errors.New("sigma condition is empty")
	}
	return tokens, nil
}

type sigmaParser struct {
	tokens []string
	pos    int
}

func (p *sigmaParser) peek() string {
	if p.pos >= len(p.tokens) {
		return ""
	}
	return p.tokens[p.pos]
}

func (p *sigmaParser) take() string {
	token := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return token
}

func (p *sigmaParser) parseOr() (sigmaExpr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for strings.EqualFold(p.peek(), "or") {
		p.take()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = orExpr{left: left, right: right}
	}
	return left, nil
}

func (p *sigmaParser) parseAnd() (sigmaExpr, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for strings.EqualFold(p.peek(), "and") {
		p.take()
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = andExpr{left: left, right: right}
	}
	return left, nil
}

func (p *sigmaParser) parseNot() (sigmaExpr, error) {
	if strings.EqualFold(p.peek(), "not") {
		p.take()
		child, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return notExpr{child: child}, nil
	}
	return p.parsePrimary()
}

func (p *sigmaParser) parsePrimary() (sigmaExpr, error) {
	token := p.peek()
	if token == "" {
		return nil, errors.New("sigma condition: unexpected end of expression")
	}
	if token == "(" {
		p.take()
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.take() != ")" {
			return nil, errors.New("sigma condition: missing closing parenthesis")
		}
		return inner, nil
	}
	lower := strings.ToLower(token)
	if lower == "all" || lower == "any" || token == "1" {
		p.take()
		if !strings.EqualFold(p.take(), "of") {
			return nil, fmt.Errorf("sigma condition: expected 'of' after %q", token)
		}
		pattern := p.take()
		if pattern == "" {
			return nil, errors.New("sigma condition: missing selection pattern after 'of'")
		}
		quantifier := "1"
		if lower == "all" {
			quantifier = "all"
		}
		if pattern != "them" && pattern != "*" {
			if _, err := path.Match(pattern, "probe"); err != nil {
				return nil, fmt.Errorf("sigma condition: invalid selection pattern %q: %w", pattern, err)
			}
		}
		return groupExpr{quantifier: quantifier, pattern: pattern}, nil
	}
	if token == ")" {
		return nil, errors.New("sigma condition: unexpected closing parenthesis")
	}
	p.take()
	return selectionExpr{name: token}, nil
}

func matchSigmaSelection(selection any, fields map[string]any) bool {
	switch value := selection.(type) {
	case map[string]any:
		if len(value) == 0 {
			return false
		}
		for key, spec := range value {
			if !matchSigmaField(key, spec, fields) {
				return false
			}
		}
		return true
	case []any:
		for _, item := range value {
			if matchSigmaSelection(item, fields) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func matchSigmaField(spec string, expected any, fields map[string]any) bool {
	parts := strings.Split(spec, "|")
	fieldName := parts[0]
	modifiers := make(map[string]bool)
	for _, modifier := range parts[1:] {
		modifiers[strings.ToLower(strings.TrimSpace(modifier))] = true
	}
	value, exists := lookupField(fields, fieldName)
	if modifiers["exists"] {
		want, err := strconv.ParseBool(fmt.Sprint(expected))
		if err != nil {
			return false
		}
		return exists == want
	}
	if !exists {
		return false
	}
	expectedValues, isList := expected.([]any)
	if !isList {
		expectedValues = []any{expected}
	}
	all := modifiers["all"]
	matchedAny := false
	for _, wanted := range expectedValues {
		if matchSigmaValue(value, wanted, modifiers) {
			if !all {
				return true
			}
			matchedAny = true
			continue
		}
		if all {
			return false
		}
	}
	if all && len(expectedValues) > 0 {
		return matchedAny
	}
	return false
}

func matchSigmaValue(actual, expected any, modifiers map[string]bool) bool {
	pattern, ok := sigmaString(expected)
	if !ok {
		return false
	}
	actualString, ok := sigmaString(actual)
	if !ok {
		return false
	}
	if modifiers["re"] {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false
		}
		return re.MatchString(actualString)
	}
	switch {
	case modifiers["startswith"]:
		pattern = pattern + "*"
	case modifiers["endswith"]:
		pattern = "*" + pattern
	case modifiers["contains"]:
		pattern = "*" + pattern + "*"
	}
	re, err := regexp.Compile(wildcardRegexp(pattern))
	if err != nil {
		return false
	}
	return re.MatchString(actualString)
}

func sigmaString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	case bool:
		return strconv.FormatBool(v), true
	case int:
		return strconv.Itoa(v), true
	case int8:
		return strconv.FormatInt(int64(v), 10), true
	case int16:
		return strconv.FormatInt(int64(v), 10), true
	case int32:
		return strconv.FormatInt(int64(v), 10), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case nil:
		return "", false
	default:
		return fmt.Sprint(v), true
	}
}

func wildcardRegexp(pattern string) string {
	var b strings.Builder
	b.WriteString("(?is)^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return b.String()
}

func lookupField(fields map[string]any, name string) (any, bool) {
	if value, ok := fields[name]; ok {
		return value, true
	}
	for key, value := range fields {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	parts := strings.Split(name, ".")
	if len(parts) < 2 {
		return nil, false
	}
	var current any = fields
	for _, part := range parts {
		switch node := current.(type) {
		case map[string]any:
			value, ok := node[part]
			if !ok {
				for key, candidate := range node {
					if strings.EqualFold(key, part) {
						value, ok = candidate, true
						break
					}
				}
			}
			if !ok {
				return nil, false
			}
			current = value
		case map[string]string:
			value, ok := node[part]
			if !ok {
				return nil, false
			}
			current = value
		default:
			return nil, false
		}
	}
	return current, true
}
