package multimodal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// DocumentExtractor extracts structured evidence from JSON and plain-text
// documents using only the standard library. JSON documents are parsed into
// field/item evidence items; text documents yield their text plus statistics.
type DocumentExtractor struct{}

// Name implements Extractor.
func (DocumentExtractor) Name() string { return "document" }

// Modality implements Extractor.
func (DocumentExtractor) Modality() Modality { return ModalityDocument }

// Supports implements Extractor.
func (DocumentExtractor) Supports(in Input) bool {
	if in.Modality != "" && in.Modality != ModalityDocument {
		return false
	}
	if in.Modality == ModalityDocument {
		return true
	}
	return InferModality(in) == ModalityDocument
}

// Extract implements Extractor.
func (DocumentExtractor) Extract(ctx context.Context, in Input) (Result, error) {
	if err := checkContext(ctx); err != nil {
		return Result{}, err
	}
	if in.Modality != "" && in.Modality != ModalityDocument {
		return Result{}, fmt.Errorf("multimodal: document extractor does not support modality %q", in.Modality)
	}
	data, err := readInput(in)
	if err != nil {
		return Result{}, err
	}
	sum := sha256Hex(data)
	record, err := BuildEvidence(in, "document", "multimodal:document:sha256:"+sum)
	if err != nil {
		return Result{}, err
	}
	result := Result{
		Modality:  ModalityDocument,
		Extractor: "document",
		Items:     []EvidenceItem{},
		Evidence:  record,
	}
	mimeType := baseMIME(in.MIMEType)
	if inputExt(in) == ".json" || mimeType == "application/json" {
		if err := extractJSON(data, sum, &result); err != nil {
			return Result{}, err
		}
		return result, nil
	}
	text := string(data)
	lines := countLines(text)
	words := len(strings.Fields(text))
	result.Items = append(result.Items, EvidenceItem{Kind: "document.text", Text: text})
	result.Summary = fmt.Sprintf("text document: %d line(s), %d word(s), %d byte(s)", lines, words, len(data))
	result.Metadata = map[string]any{
		"format":      "text",
		"line_count":  lines,
		"word_count":  words,
		"byte_length": len(data),
		"sha256":      sum,
	}
	return result, nil
}

func extractJSON(data []byte, sum string, result *Result) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return fmt.Errorf("multimodal: invalid JSON document: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multimodal: invalid JSON document: multiple top-level values")
		}
		return fmt.Errorf("multimodal: invalid JSON document: %w", err)
	}
	result.Metadata = map[string]any{
		"format":      "json",
		"byte_length": len(data),
		"sha256":      sum,
	}
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			result.Items = append(result.Items, EvidenceItem{
				Kind: "json_field",
				Text: key,
				Data: map[string]any{"key": key, "type": jsonTypeName(typed[key]), "value": typed[key]},
			})
		}
		result.Summary = fmt.Sprintf("JSON document: object with %d top-level field(s)", len(keys))
		result.Metadata["top_level_type"] = "object"
		result.Metadata["field_count"] = len(keys)
	case []any:
		for index, item := range typed {
			result.Items = append(result.Items, EvidenceItem{
				Kind: "json_item",
				Data: map[string]any{"index": index, "type": jsonTypeName(item), "value": item},
			})
		}
		result.Summary = fmt.Sprintf("JSON document: array with %d item(s)", len(typed))
		result.Metadata["top_level_type"] = "array"
		result.Metadata["item_count"] = len(typed)
	default:
		result.Items = append(result.Items, EvidenceItem{
			Kind: "json_value",
			Data: map[string]any{"type": jsonTypeName(value), "value": value},
		})
		result.Summary = fmt.Sprintf("JSON document: %s value", jsonTypeName(value))
		result.Metadata["top_level_type"] = jsonTypeName(value)
	}
	return nil
}

func jsonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number, float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}
