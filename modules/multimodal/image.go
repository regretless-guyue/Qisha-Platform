package multimodal

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
)

// ImageExtractor is a deterministic metadata/stub extractor for images. It
// decodes only the image header (format, width, height) with the standard
// library and never calls an external vision model. Unknown or corrupt image
// payloads still produce a metadata stub with a warning.
type ImageExtractor struct{}

// Name implements Extractor.
func (ImageExtractor) Name() string { return "image" }

// Modality implements Extractor.
func (ImageExtractor) Modality() Modality { return ModalityImage }

// Supports implements Extractor.
func (ImageExtractor) Supports(in Input) bool {
	if in.Modality != "" && in.Modality != ModalityImage {
		return false
	}
	if in.Modality == ModalityImage {
		return true
	}
	return InferModality(in) == ModalityImage
}

// Extract implements Extractor.
func (ImageExtractor) Extract(ctx context.Context, in Input) (Result, error) {
	if err := checkContext(ctx); err != nil {
		return Result{}, err
	}
	if in.Modality != "" && in.Modality != ModalityImage {
		return Result{}, fmt.Errorf("multimodal: image extractor does not support modality %q", in.Modality)
	}
	data, err := readInput(in)
	if err != nil {
		return Result{}, err
	}
	sum := sha256Hex(data)
	record, err := BuildEvidence(in, "image", "multimodal:image:sha256:"+sum)
	if err != nil {
		return Result{}, err
	}

	contentType := strings.TrimSpace(in.MIMEType)
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	format := strings.TrimPrefix(inputExt(in), ".")
	width, height := 0, 0
	decoded := false
	if config, formatName, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		width, height, format, decoded = config.Width, config.Height, formatName, true
	} else {
		// Expected for stubs / unsupported containers: keep going with metadata.
		if format == "" {
			format = mimeSubtype(contentType)
		}
		if format == "" {
			format = "unknown"
		}
	}

	metadata := map[string]any{
		"format":       format,
		"width":        width,
		"height":       height,
		"bytes":        len(data),
		"sha256":       sum,
		"content_type": contentType,
		"decoded":      decoded,
	}
	result := Result{
		Modality:  ModalityImage,
		Extractor: "image",
		Summary:   fmt.Sprintf("image metadata: format=%s width=%d height=%d bytes=%d", format, width, height, len(data)),
		Items: []EvidenceItem{
			{Kind: "image.metadata", Data: cloneStringMap(metadata)},
			{Kind: "image.stub", Text: fmt.Sprintf("image stub: format=%s width=%d height=%d bytes=%d sha256=%s", format, width, height, len(data), sum)},
		},
		Metadata: metadata,
		Evidence: record,
	}
	if !decoded {
		result.Warnings = append(result.Warnings, "image dimensions unavailable: header could not be decoded; returning metadata-only stub")
	}
	return result, nil
}
