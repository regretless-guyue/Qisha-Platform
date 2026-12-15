// Package multimodal reserves structured extraction for image, audio and
// document inputs and converts them into structured evidence linked to the
// canonical core/evidence.Record. It contains deterministic,
// standard-library-only extractors and never calls external model APIs.
package multimodal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/core/evidence"
)

// Modality identifies the kind of input an extractor handles.
type Modality string

const (
	ModalityImage    Modality = "image"
	ModalityAudio    Modality = "audio"
	ModalityDocument Modality = "document"
)

// Valid reports whether m is a reserved modality.
func (m Modality) Valid() bool {
	switch m {
	case ModalityImage, ModalityAudio, ModalityDocument:
		return true
	default:
		return false
	}
}

// Input is one multimodal artifact to extract from. Data takes precedence over
// Path when both are provided. The optional evidence fields feed the linked
// evidence.Record; sensible local defaults are applied when they are empty.
type Input struct {
	Modality      Modality `json:"modality,omitempty"`
	Path          string   `json:"path,omitempty"`
	Filename      string   `json:"filename,omitempty"`
	MIMEType      string   `json:"mime_type,omitempty"`
	Data          []byte   `json:"-"`
	Target        string   `json:"target,omitempty"`
	SessionID     string   `json:"session_id,omitempty"`
	Module        string   `json:"module,omitempty"`
	Action        string   `json:"action,omitempty"`
	EvidenceLevel string   `json:"evidence_level,omitempty"`
	PocRef        string   `json:"poc_ref,omitempty"`
}

// EvidenceItem is one structured evidence item produced by an extractor.
type EvidenceItem struct {
	Kind       string         `json:"kind"`
	Text       string         `json:"text,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
	Confidence float64        `json:"confidence,omitempty"`
}

// Result is the structured output of an extractor. Evidence links the result
// to the canonical core/evidence record exchanged by Qisha modules.
type Result struct {
	Modality  Modality        `json:"modality"`
	Extractor string          `json:"extractor"`
	Summary   string          `json:"summary"`
	Items     []EvidenceItem  `json:"items"`
	Metadata  map[string]any  `json:"metadata,omitempty"`
	Evidence  evidence.Record `json:"evidence"`
	Warnings  []string        `json:"warnings,omitempty"`
}

// Extractor converts one modality's input into structured evidence. Future
// image/audio/doc model backends can implement this interface and be plugged
// into a Registry without changing callers.
type Extractor interface {
	Name() string
	Modality() Modality
	Supports(in Input) bool
	Extract(ctx context.Context, in Input) (Result, error)
}

// BuildEvidence constructs a canonical evidence.Record for an extraction.
// Module defaults to evidence.ModuleRecon, target to the input name, session to
// "multimodal-local", action to "multimodal.extract", level to L1, and the PoC
// reference to artifactRef (or a deterministic extractor/input reference).
// Extraction alone never confirms a finding, so status is "unverified".
func BuildEvidence(in Input, extractorName, artifactRef string) (evidence.Record, error) {
	module := strings.TrimSpace(in.Module)
	if module == "" {
		module = evidence.ModuleRecon
	}
	target := strings.TrimSpace(in.Target)
	if target == "" {
		target = inputName(in)
	}
	if target == "" {
		target = "multimodal-input"
	}
	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		sessionID = "multimodal-local"
	}
	action := strings.TrimSpace(in.Action)
	if action == "" {
		action = "multimodal.extract"
	}
	level := strings.TrimSpace(in.EvidenceLevel)
	if level == "" {
		level = evidence.LevelL1
	}
	pocRef := strings.TrimSpace(in.PocRef)
	if pocRef == "" {
		pocRef = strings.TrimSpace(artifactRef)
	}
	if pocRef == "" {
		pocRef = "multimodal:" + extractorName + ":" + inputName(in)
	}
	return evidence.New(module, target, action, sessionID, level, pocRef, evidence.StatusUnverified, false)
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func inputName(in Input) string {
	if name := strings.TrimSpace(in.Filename); name != "" {
		return name
	}
	if path := strings.TrimSpace(in.Path); path != "" {
		return filepath.Base(path)
	}
	return ""
}

func inputExt(in Input) string {
	return strings.ToLower(filepath.Ext(inputName(in)))
}

func readInput(in Input) ([]byte, error) {
	if in.Data != nil {
		return in.Data, nil
	}
	path := strings.TrimSpace(in.Path)
	if path == "" {
		return nil, fmt.Errorf("multimodal: input has no data or path")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("multimodal: read %q: %w", path, err)
	}
	return data, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func baseMIME(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if i := strings.IndexByte(value, ';'); i >= 0 {
		value = strings.TrimSpace(value[:i])
	}
	return value
}

func mimeSubtype(contentType string) string {
	ct := baseMIME(contentType)
	if i := strings.IndexByte(ct, '/'); i >= 0 {
		return ct[i+1:]
	}
	return ""
}

func cloneStringMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
