// Package mcpbridge exposes Qisha tools as schema-described, risk-graded MCP
// tools. It is a thin adapter: actual execution always goes through
// core/execution.Gateway.
package mcpbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
)

// Property is a JSON-Schema subset used by MCP tool inputSchema.
type Property struct {
	Type        string    `json:"type"`
	Description string    `json:"description,omitempty"`
	Default     any       `json:"default,omitempty"`
	Enum        []any     `json:"enum,omitempty"`
	Items       *Property `json:"items,omitempty"`
}

// Schema is an MCP-compatible inputSchema.
type Schema struct {
	Type                 string              `json:"type"`
	Properties           map[string]Property `json:"properties,omitempty"`
	Required             []string            `json:"required,omitempty"`
	AdditionalProperties *bool               `json:"additionalProperties,omitempty"`
}

// Validate checks the schema shape at registration time.
func (s Schema) Validate() error {
	if s.Type != "" && s.Type != "object" {
		return fmt.Errorf("inputSchema.type must be object, got %q", s.Type)
	}
	if len(s.Properties) == 0 {
		return errors.New("inputSchema must declare at least one property")
	}
	for name, prop := range s.Properties {
		if strings.TrimSpace(name) == "" {
			return errors.New("inputSchema property name is empty")
		}
		if err := validateProperty(prop); err != nil {
			return fmt.Errorf("property %s: %w", name, err)
		}
	}
	seen := make(map[string]bool, len(s.Required))
	for _, name := range s.Required {
		if _, ok := s.Properties[name]; !ok {
			return fmt.Errorf("required property %q is not declared", name)
		}
		if seen[name] {
			return fmt.Errorf("required property %q is duplicated", name)
		}
		seen[name] = true
	}
	return nil
}

func validateProperty(p Property) error {
	switch p.Type {
	case "string", "integer", "number", "boolean", "object", "array":
	case "":
		return errors.New("type is required")
	default:
		return fmt.Errorf("unsupported type %q", p.Type)
	}
	if len(p.Enum) > 0 && p.Type == "array" {
		return errors.New("array enum is not supported")
	}
	if p.Items != nil {
		if p.Type != "array" {
			return errors.New("items is only valid for array properties")
		}
		if err := validateProperty(*p.Items); err != nil {
			return fmt.Errorf("items: %w", err)
		}
	}
	if p.Type == "array" && p.Items == nil {
		return errors.New("array property requires items")
	}
	if p.Default != nil {
		if err := validateValue(p, p.Default); err != nil {
			return fmt.Errorf("default: %w", err)
		}
	}
	return nil
}

// ValidateArgs validates a JSON-decoded argument map against the schema.
func (s Schema) ValidateArgs(args map[string]any) error {
	if args == nil {
		args = map[string]any{}
	}
	if s.AdditionalProperties != nil && !*s.AdditionalProperties {
		for name := range args {
			if _, ok := s.Properties[name]; !ok {
				return fmt.Errorf("unknown argument %q", name)
			}
		}
	}
	for _, name := range s.Required {
		value, ok := args[name]
		if !ok || value == nil {
			return fmt.Errorf("missing required argument %q", name)
		}
	}
	for name, value := range args {
		prop, ok := s.Properties[name]
		if !ok {
			continue
		}
		if value == nil {
			// Optional null values are treated as absent.
			continue
		}
		if err := validateValue(prop, value); err != nil {
			return fmt.Errorf("argument %q: %w", name, err)
		}
	}
	return nil
}

func validateValue(prop Property, value any) error {
	if value == nil {
		return nil
	}
	switch prop.Type {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("expected string, got %T", value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("expected boolean, got %T", value)
		}
	case "number":
		if !isNumber(value) {
			return fmt.Errorf("expected number, got %T", value)
		}
	case "integer":
		if !isInteger(value) {
			return fmt.Errorf("expected integer, got %T", value)
		}
	case "array":
		list, ok := value.([]any)
		if !ok {
			// Also accept typed slices that callers build in Go.
			rv := reflect.ValueOf(value)
			if rv.Kind() != reflect.Slice {
				return fmt.Errorf("expected array, got %T", value)
			}
			list = make([]any, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				list[i] = rv.Index(i).Interface()
			}
		}
		for i, item := range list {
			if err := validateValue(*prop.Items, item); err != nil {
				return fmt.Errorf("index %d: %w", i, err)
			}
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return fmt.Errorf("expected object, got %T", value)
		}
	default:
		return fmt.Errorf("unsupported schema type %q", prop.Type)
	}
	if len(prop.Enum) > 0 {
		found := false
		for _, candidate := range prop.Enum {
			if equalJSONValue(candidate, value) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("value %v is not in enum", value)
		}
	}
	return nil
}

func isNumber(value any) bool {
	switch value.(type) {
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return true
	default:
		return false
	}
}

func isInteger(value any) bool {
	switch v := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float64:
		return v == float64(int64(v))
	case float32:
		return v == float32(int64(v))
	case json.Number:
		_, err := v.Int64()
		return err == nil
	default:
		return false
	}
}

func equalJSONValue(a, b any) bool {
	if isNumber(a) && isNumber(b) {
		return toFloat(a) == toFloat(b)
	}
	return reflect.DeepEqual(a, b)
}

func toFloat(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int8:
		return float64(v)
	case int16:
		return float64(v)
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case uint:
		return float64(v)
	case uint8:
		return float64(v)
	case uint16:
		return float64(v)
	case uint32:
		return float64(v)
	case uint64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	default:
		return 0
	}
}

func applyDefaults(schema Schema, args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	for name, prop := range schema.Properties {
		if _, ok := out[name]; !ok && prop.Default != nil {
			out[name] = prop.Default
		}
	}
	return out
}

// RiskRank is exported for sorting tool lists by severity.
func RiskRank(risk execution.Risk) int {
	rank, _ := risk.Rank()
	return rank
}
