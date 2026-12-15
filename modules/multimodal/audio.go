package multimodal

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"
)

// AudioExtractor is a deterministic metadata/stub extractor for audio inputs.
// It never transcribes or calls an external model. For WAV (RIFF/WAVE) inputs
// it parses the fmt/data chunks for channels, sample rate, bit depth and
// duration; other formats yield format/byte/hash metadata plus a stub item.
type AudioExtractor struct{}

// Name implements Extractor.
func (AudioExtractor) Name() string { return "audio" }

// Modality implements Extractor.
func (AudioExtractor) Modality() Modality { return ModalityAudio }

// Supports implements Extractor.
func (AudioExtractor) Supports(in Input) bool {
	if in.Modality != "" && in.Modality != ModalityAudio {
		return false
	}
	if in.Modality == ModalityAudio {
		return true
	}
	return InferModality(in) == ModalityAudio
}

// Extract implements Extractor.
func (AudioExtractor) Extract(ctx context.Context, in Input) (Result, error) {
	if err := checkContext(ctx); err != nil {
		return Result{}, err
	}
	if in.Modality != "" && in.Modality != ModalityAudio {
		return Result{}, fmt.Errorf("multimodal: audio extractor does not support modality %q", in.Modality)
	}
	data, err := readInput(in)
	if err != nil {
		return Result{}, err
	}
	sum := sha256Hex(data)
	record, err := BuildEvidence(in, "audio", "multimodal:audio:sha256:"+sum)
	if err != nil {
		return Result{}, err
	}

	contentType := strings.TrimSpace(in.MIMEType)
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	format := strings.TrimPrefix(inputExt(in), ".")
	if isWAV(data) {
		format = "wav"
	}
	if format == "" {
		format = mimeSubtype(contentType)
	}
	if format == "" {
		format = "unknown"
	}

	metadata := map[string]any{
		"format":       format,
		"bytes":        len(data),
		"sha256":       sum,
		"content_type": contentType,
	}
	var warnings []string
	if info, ok := parseWAV(data); ok {
		metadata["channels"] = info.channels
		metadata["sample_rate"] = info.sampleRate
		metadata["bits_per_sample"] = info.bitsPerSample
		if info.dataFound && info.byteRate > 0 {
			metadata["duration_ms"] = int64(info.dataSize) * 1000 / int64(info.byteRate)
		}
	} else if isWAV(data) {
		warnings = append(warnings, "audio header could not be parsed; returning partial metadata")
	} else {
		warnings = append(warnings, "audio content is not decoded; returning deterministic metadata stub")
	}

	stub := fmt.Sprintf("audio stub: format=%s bytes=%d sha256=%s", format, len(data), sum)
	if duration, ok := metadata["duration_ms"]; ok {
		stub += fmt.Sprintf(" duration_ms=%v", duration)
	}
	result := Result{
		Modality:  ModalityAudio,
		Extractor: "audio",
		Summary:   fmt.Sprintf("audio metadata: format=%s bytes=%d", format, len(data)),
		Items: []EvidenceItem{
			{Kind: "audio.metadata", Data: cloneStringMap(metadata)},
			{Kind: "audio.stub", Text: stub},
		},
		Metadata: metadata,
		Evidence: record,
		Warnings: warnings,
	}
	return result, nil
}

// wavInfo holds the WAV header fields needed for metadata evidence.
type wavInfo struct {
	channels      int
	sampleRate    int
	bitsPerSample int
	byteRate      uint32
	dataSize      int
	dataFound     bool
}

func isWAV(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE"
}

// parseWAV walks RIFF chunks looking for "fmt " and "data". It returns false
// when the payload is not a WAV file or no usable fmt chunk exists.
func parseWAV(data []byte) (wavInfo, bool) {
	var info wavInfo
	if !isWAV(data) {
		return info, false
	}
	haveFmt := false
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		offset += 8
		if size < 0 {
			return info, false
		}
		end := offset + size
		if end < offset || end > len(data) {
			if chunkID == "data" && haveFmt {
				info.dataSize = len(data) - offset
				info.dataFound = true
				return info, true
			}
			return info, false
		}
		switch chunkID {
		case "fmt ":
			if size >= 16 {
				info.channels = int(binary.LittleEndian.Uint16(data[offset+2 : offset+4]))
				info.sampleRate = int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
				info.byteRate = binary.LittleEndian.Uint32(data[offset+8 : offset+12])
				info.bitsPerSample = int(binary.LittleEndian.Uint16(data[offset+14 : offset+16]))
				haveFmt = true
			}
		case "data":
			if haveFmt {
				info.dataSize = size
				info.dataFound = true
				return info, true
			}
		}
		offset = end
		if offset%2 != 0 {
			offset++
		}
	}
	if haveFmt {
		return info, true
	}
	return info, false
}
