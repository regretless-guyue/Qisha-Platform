package multimodal

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/core/evidence"
)

// Registry is a concurrency-safe name- and modality-based registry of
// extractors. Resolution is deterministic: candidates are sorted by Name and
// the first supporting extractor wins.
type Registry struct {
	mu         sync.RWMutex
	extractors map[string]Extractor
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{extractors: make(map[string]Extractor)}
}

// DefaultRegistry returns a registry with the built-in deterministic document,
// image and audio extractors registered.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	for _, e := range []Extractor{DocumentExtractor{}, ImageExtractor{}, AudioExtractor{}} {
		_ = r.Register(e)
	}
	return r
}

// Register adds an extractor. Names must be non-empty and unique, and the
// extractor must declare a valid modality.
func (r *Registry) Register(e Extractor) error {
	if e == nil {
		return fmt.Errorf("multimodal: extractor is nil")
	}
	name := strings.TrimSpace(e.Name())
	if name == "" {
		return fmt.Errorf("multimodal: extractor name is required")
	}
	if !e.Modality().Valid() {
		return fmt.Errorf("multimodal: extractor %q has unsupported modality %q", name, e.Modality())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.extractors == nil {
		r.extractors = make(map[string]Extractor)
	}
	if _, exists := r.extractors[name]; exists {
		return fmt.Errorf("multimodal: extractor %q already registered", name)
	}
	r.extractors[name] = e
	return nil
}

// Get returns a registered extractor by name.
func (r *Registry) Get(name string) (Extractor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.extractors[strings.TrimSpace(name)]
	return e, ok
}

// List returns all extractors sorted by name.
func (r *Registry) List() []Extractor {
	r.mu.RLock()
	out := make([]Extractor, 0, len(r.extractors))
	for _, e := range r.extractors {
		out = append(out, e)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Resolve selects the extractor for an input. The modality is taken from
// Input.Modality or inferred from MIME type, extension or (for in-memory data)
// content sniffing. Among supporting extractors with that modality, the
// lexicographically first name wins. When Input.Modality is empty and the
// inferred modality yields no candidate (for example a custom extension whose
// bytes look like plain text), any extractor that Supports the input is used.
func (r *Registry) Resolve(in Input) (Extractor, error) {
	modality := in.Modality
	if modality == "" {
		modality = InferModality(in)
	}
	collect := func(filterModality bool) []Extractor {
		r.mu.RLock()
		defer r.mu.RUnlock()
		candidates := make([]Extractor, 0, len(r.extractors))
		for _, e := range r.extractors {
			if filterModality && modality != "" && e.Modality() != modality {
				continue
			}
			if e.Supports(in) {
				candidates = append(candidates, e)
			}
		}
		return candidates
	}
	candidates := collect(true)
	if len(candidates) == 0 && in.Modality == "" {
		candidates = collect(false)
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("multimodal: no extractor registered for input (modality=%q, name=%q)", modality, inputName(in))
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Name() < candidates[j].Name() })
	return candidates[0], nil
}

// Extract resolves the extractor for in and runs it.
func (r *Registry) Extract(ctx context.Context, in Input) (Result, error) {
	e, err := r.Resolve(in)
	if err != nil {
		return Result{}, err
	}
	return r.extractWith(ctx, e, in)
}

// ExtractNamed runs a specific registered extractor, rejecting inputs it does
// not support.
func (r *Registry) ExtractNamed(ctx context.Context, name string, in Input) (Result, error) {
	e, ok := r.Get(name)
	if !ok {
		return Result{}, fmt.Errorf("multimodal: extractor %q not found", name)
	}
	if !e.Supports(in) {
		return Result{}, fmt.Errorf("multimodal: extractor %q does not support input", name)
	}
	return r.extractWith(ctx, e, in)
}

func (r *Registry) extractWith(ctx context.Context, e Extractor, in Input) (Result, error) {
	if err := checkContext(ctx); err != nil {
		return Result{}, err
	}
	result, err := e.Extract(ctx, in)
	if err != nil {
		return Result{}, err
	}
	if result.Modality == "" {
		result.Modality = e.Modality()
	}
	if result.Extractor == "" {
		result.Extractor = e.Name()
	}
	if result.Items == nil {
		result.Items = []EvidenceItem{}
	}
	if result.Evidence == (evidence.Record{}) {
		record, err := BuildEvidence(in, e.Name(), "")
		if err != nil {
			return Result{}, err
		}
		result.Evidence = record
	}
	if err := result.Evidence.Validate(); err != nil {
		return Result{}, fmt.Errorf("multimodal: invalid evidence record: %w", err)
	}
	return result, nil
}

// InferModality derives the modality from an explicit Input.Modality, MIME
// type, filename extension or in-memory content sniffing (in that order).
func InferModality(in Input) Modality {
	if in.Modality != "" {
		return in.Modality
	}
	mimeType := baseMIME(in.MIMEType)
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return ModalityImage
	case strings.HasPrefix(mimeType, "audio/"):
		return ModalityAudio
	case strings.HasPrefix(mimeType, "text/"), mimeType == "application/json", mimeType == "application/x-ndjson":
		return ModalityDocument
	}
	if m, ok := modalityByExtension(inputExt(in)); ok {
		return m
	}
	if in.Data != nil {
		contentType := baseMIME(http.DetectContentType(in.Data))
		switch {
		case strings.HasPrefix(contentType, "image/"):
			return ModalityImage
		case strings.HasPrefix(contentType, "audio/"):
			return ModalityAudio
		case strings.HasPrefix(contentType, "text/"), contentType == "application/json":
			return ModalityDocument
		}
	}
	return ""
}

func modalityByExtension(ext string) (Modality, bool) {
	switch ext {
	case ".json", ".txt", ".md", ".markdown", ".log", ".csv", ".tsv", ".yaml", ".yml", ".xml", ".html", ".htm":
		return ModalityDocument, true
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return ModalityImage, true
	case ".mp3", ".wav", ".ogg", ".oga", ".flac", ".m4a", ".aac", ".opus":
		return ModalityAudio, true
	default:
		return "", false
	}
}
