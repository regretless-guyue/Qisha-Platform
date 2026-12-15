package multimodal

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/core/evidence"
)

func TestDefaultRegistryResolveAndInferModality(t *testing.T) {
	reg := DefaultRegistry()
	list := reg.List()
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	if got, want := strings.Join(names, ","), "audio,document,image"; got != want {
		t.Fatalf("registry names = %q, want %q", got, want)
	}
	if e, ok := reg.Get("document"); !ok || e.Modality() != ModalityDocument {
		t.Fatalf("Get(document) = %v, %v", e, ok)
	}
	if _, ok := reg.Get("missing"); ok {
		t.Fatalf("Get(missing) unexpectedly succeeded")
	}

	resolveCases := []struct {
		name     string
		in       Input
		wantName string
	}{
		{"json extension", Input{Filename: "report.json"}, "document"},
		{"uppercase png extension", Input{Filename: "shot.PNG"}, "image"},
		{"wav path extension", Input{Path: filepath.Join("tmp", "clip.wav")}, "audio"},
		{"json mime", Input{MIMEType: "application/json; charset=utf-8", Filename: "blob.dat"}, "document"},
		{"text mime", Input{MIMEType: "text/plain"}, "document"},
		{"image mime", Input{MIMEType: "image/jpeg", Filename: "blob.dat"}, "image"},
		{"audio mime", Input{MIMEType: "audio/mpeg", Filename: "blob.dat"}, "audio"},
		{"explicit document modality", Input{Modality: ModalityDocument, Filename: "blob.bin"}, "document"},
		{"explicit image modality", Input{Modality: ModalityImage, Filename: "blob.bin"}, "image"},
		{"explicit audio modality", Input{Modality: ModalityAudio, Filename: "blob.bin"}, "audio"},
	}
	for _, tc := range resolveCases {
		t.Run(tc.name, func(t *testing.T) {
			e, err := reg.Resolve(tc.in)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if e.Name() != tc.wantName {
				t.Fatalf("Resolve = %q, want %q", e.Name(), tc.wantName)
			}
		})
	}

	inferCases := []struct {
		name string
		in   Input
		want Modality
	}{
		{"explicit", Input{Modality: ModalityImage, Filename: "a.json"}, ModalityImage},
		{"text extension", Input{Filename: "notes.md"}, ModalityDocument},
		{"csv extension", Input{Filename: "rows.csv"}, ModalityDocument},
		{"jpeg extension", Input{Filename: "photo.jpeg"}, ModalityImage},
		{"ogg extension", Input{Filename: "voice.ogg"}, ModalityAudio},
		{"content sniff image", Input{Data: []byte("\x89PNG\r\n\x1a\n")}, ModalityImage},
		{"content sniff text", Input{Data: []byte("hello world\n")}, ModalityDocument},
		{"unknown", Input{Filename: "archive.bin", Data: []byte{0x00, 0x01, 0x02, 0x03}}, ""},
	}
	for _, tc := range inferCases {
		if got := InferModality(tc.in); got != tc.want {
			t.Errorf("InferModality(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	if _, err := reg.Resolve(Input{Filename: "archive.bin", Data: []byte{0x00, 0x01, 0x02, 0x03}}); err == nil {
		t.Fatalf("Resolve succeeded for unsupported binary input")
	}
}

func TestDocumentExtractorJSON(t *testing.T) {
	reg := DefaultRegistry()
	data := []byte(`{"b": 2, "a": "x", "nested": {"k": true}}`)
	in := Input{
		Modality:  ModalityDocument,
		Filename:  "report.json",
		Data:      data,
		Target:    "doc-target",
		SessionID: "doc-session",
	}
	res, err := reg.Extract(context.Background(), in)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Modality != ModalityDocument || res.Extractor != "document" {
		t.Fatalf("result header = %q/%q", res.Modality, res.Extractor)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %+v, want 3 json_field items", res.Items)
	}
	wants := []struct {
		key      string
		typeName string
	}{
		{"a", "string"},
		{"b", "number"},
		{"nested", "object"},
	}
	for i, want := range wants {
		item := res.Items[i]
		if item.Kind != "json_field" || item.Text != want.key {
			t.Fatalf("item[%d] = %+v, want json_field %q", i, item, want.key)
		}
		if item.Data["key"] != want.key || item.Data["type"] != want.typeName {
			t.Fatalf("item[%d].Data = %+v, want key %q type %q", i, item.Data, want.key, want.typeName)
		}
	}
	if value, ok := res.Items[0].Data["value"].(string); !ok || value != "x" {
		t.Fatalf("field a value = %#v", res.Items[0].Data["value"])
	}
	if number, ok := res.Items[1].Data["value"].(json.Number); !ok || number.String() != "2" {
		t.Fatalf("field b value = %#v, want json.Number(2)", res.Items[1].Data["value"])
	}
	if _, ok := res.Items[2].Data["value"].(map[string]any); !ok {
		t.Fatalf("nested value is not an object: %#v", res.Items[2].Data["value"])
	}
	if res.Metadata["format"] != "json" || res.Metadata["top_level_type"] != "object" || res.Metadata["field_count"] != 3 {
		t.Fatalf("metadata = %+v", res.Metadata)
	}
	if !strings.Contains(res.Summary, "object with 3 top-level field") {
		t.Fatalf("summary = %q", res.Summary)
	}
	checkEvidence(t, res, "multimodal:document:sha256:"+sha256Hex(data), "doc-target", "doc-session")
}

func TestDocumentExtractorTextAndArrays(t *testing.T) {
	reg := DefaultRegistry()
	content := "alpha beta\nsecond line\n"

	t.Run("text", func(t *testing.T) {
		res, err := reg.Extract(context.Background(), Input{
			Modality: ModalityDocument, Filename: "notes.txt", Data: []byte(content), Target: "doc", SessionID: "s",
		})
		if err != nil {
			t.Fatalf("Extract: %v", err)
		}
		if len(res.Items) != 1 || res.Items[0].Kind != "document.text" || res.Items[0].Text != content {
			t.Fatalf("items = %+v", res.Items)
		}
		if res.Metadata["format"] != "text" || res.Metadata["line_count"] != 2 || res.Metadata["word_count"] != 4 || res.Metadata["byte_length"] != len(content) {
			t.Fatalf("metadata = %+v", res.Metadata)
		}
		wantSummary := "text document: 2 line(s), 4 word(s), " + strconv.Itoa(len(content)) + " byte(s)"
		if res.Summary != wantSummary {
			t.Fatalf("summary = %q, want %q", res.Summary, wantSummary)
		}
	})

	t.Run("json array", func(t *testing.T) {
		data := []byte(`[1, {"x": true}]`)
		res, err := reg.Extract(context.Background(), Input{
			Modality: ModalityDocument, Filename: "items.json", Data: data, Target: "doc", SessionID: "s",
		})
		if err != nil {
			t.Fatalf("Extract: %v", err)
		}
		if len(res.Items) != 2 || res.Items[0].Kind != "json_item" || res.Items[1].Kind != "json_item" {
			t.Fatalf("items = %+v", res.Items)
		}
		if res.Items[0].Data["index"] != 0 || res.Items[1].Data["index"] != 1 {
			t.Fatalf("item indices = %+v", res.Items)
		}
		if res.Metadata["top_level_type"] != "array" || res.Metadata["item_count"] != 2 {
			t.Fatalf("metadata = %+v", res.Metadata)
		}
	})

	t.Run("json scalar", func(t *testing.T) {
		res, err := reg.Extract(context.Background(), Input{
			Modality: ModalityDocument, Filename: "value.json", Data: []byte(`"hello"`), Target: "doc", SessionID: "s",
		})
		if err != nil {
			t.Fatalf("Extract: %v", err)
		}
		if len(res.Items) != 1 || res.Items[0].Kind != "json_value" || res.Metadata["top_level_type"] != "string" {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("mime driven json", func(t *testing.T) {
		res, err := reg.Extract(context.Background(), Input{
			MIMEType: "application/json", Filename: "payload.dat", Data: []byte(`{"a":1}`), Target: "doc", SessionID: "s",
		})
		if err != nil {
			t.Fatalf("Extract: %v", err)
		}
		if len(res.Items) != 1 || res.Items[0].Kind != "json_field" {
			t.Fatalf("items = %+v", res.Items)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		if _, err := reg.Extract(context.Background(), Input{
			Modality: ModalityDocument, Filename: "broken.json", Data: []byte(`{"a":`), Target: "doc", SessionID: "s",
		}); err == nil {
			t.Fatalf("invalid JSON accepted")
		}
	})

	t.Run("multiple json values", func(t *testing.T) {
		if _, err := reg.Extract(context.Background(), Input{
			Modality: ModalityDocument, Filename: "broken.json", Data: []byte(`{} {}`), Target: "doc", SessionID: "s",
		}); err == nil || !strings.Contains(err.Error(), "multiple top-level values") {
			t.Fatalf("multiple JSON values err = %v", err)
		}
	})
}

func checkEvidence(t *testing.T, res Result, wantPocRef, wantTarget, wantSession string) {
	t.Helper()
	rec := res.Evidence
	if rec.Module != evidence.ModuleRecon {
		t.Errorf("evidence module = %q, want %q", rec.Module, evidence.ModuleRecon)
	}
	if rec.Target != wantTarget {
		t.Errorf("evidence target = %q, want %q", rec.Target, wantTarget)
	}
	if rec.Action != "multimodal.extract" {
		t.Errorf("evidence action = %q, want multimodal.extract", rec.Action)
	}
	if rec.SessionID != wantSession {
		t.Errorf("evidence session_id = %q, want %q", rec.SessionID, wantSession)
	}
	if rec.EvidenceLevel != evidence.LevelL1 {
		t.Errorf("evidence level = %q, want L1", rec.EvidenceLevel)
	}
	if rec.Status != evidence.StatusUnverified {
		t.Errorf("evidence status = %q, want unverified", rec.Status)
	}
	if rec.PocRef != wantPocRef {
		t.Errorf("evidence poc_ref = %q, want %q", rec.PocRef, wantPocRef)
	}
	if err := rec.Validate(); err != nil {
		t.Errorf("evidence record invalid: %v", err)
	}
}

func TestImageExtractorPNGAndStub(t *testing.T) {
	reg := DefaultRegistry()

	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	pngBytes := buf.Bytes()
	res, err := reg.Extract(context.Background(), Input{
		Modality: ModalityImage, Filename: "pixel.png", Data: pngBytes, Target: "asset-1", SessionID: "sess-1",
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Modality != ModalityImage || res.Extractor != "image" {
		t.Fatalf("result header = %q/%q", res.Modality, res.Extractor)
	}
	if len(res.Items) != 2 || res.Items[0].Kind != "image.metadata" || res.Items[1].Kind != "image.stub" {
		t.Fatalf("items = %+v", res.Items)
	}
	if res.Metadata["format"] != "png" || res.Metadata["width"] != 2 || res.Metadata["height"] != 1 || res.Metadata["decoded"] != true {
		t.Fatalf("metadata = %+v", res.Metadata)
	}
	if res.Metadata["bytes"] != len(pngBytes) || res.Metadata["sha256"] != sha256Hex(pngBytes) {
		t.Fatalf("metadata hashes/size = %+v", res.Metadata)
	}
	if res.Items[0].Data["width"] != 2 || res.Items[0].Data["format"] != "png" {
		t.Fatalf("item data = %+v", res.Items[0].Data)
	}
	if !strings.Contains(res.Items[1].Text, "image stub: format=png width=2 height=1") {
		t.Fatalf("stub text = %q", res.Items[1].Text)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
	checkEvidence(t, res, "multimodal:image:sha256:"+sha256Hex(pngBytes), "asset-1", "sess-1")

	// Corrupt/unsupported image data still yields a deterministic metadata stub.
	bad := []byte("not an image")
	badRes, err := reg.Extract(context.Background(), Input{
		Modality: ModalityImage, Filename: "broken.png", Data: bad, Target: "asset-2", SessionID: "sess-2",
	})
	if err != nil {
		t.Fatalf("Extract(bad image): %v", err)
	}
	if badRes.Metadata["decoded"] != false || badRes.Metadata["width"] != 0 || badRes.Metadata["height"] != 0 {
		t.Fatalf("bad image metadata = %+v", badRes.Metadata)
	}
	if len(badRes.Items) != 2 || badRes.Items[0].Kind != "image.metadata" || badRes.Items[1].Kind != "image.stub" {
		t.Fatalf("bad image items = %+v", badRes.Items)
	}
	if len(badRes.Warnings) == 0 {
		t.Fatalf("bad image should carry a warning")
	}
	checkEvidence(t, badRes, "multimodal:image:sha256:"+sha256Hex(bad), "asset-2", "sess-2")
}

func TestImageAndAudioEvidenceOverride(t *testing.T) {
	reg := DefaultRegistry()
	in := Input{
		Modality:      ModalityImage,
		Filename:      "stub.jpg",
		Data:          []byte("jpeg-ish bytes"),
		Target:        "host-1",
		SessionID:     "s1",
		Module:        evidence.ModuleRecon,
		Action:        "ingest.image",
		EvidenceLevel: evidence.LevelL2,
		PocRef:        "poc://candidate/1",
	}
	res, err := reg.Extract(context.Background(), in)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	rec := res.Evidence
	if rec.Target != "host-1" || rec.SessionID != "s1" || rec.Action != "ingest.image" || rec.EvidenceLevel != evidence.LevelL2 || rec.PocRef != "poc://candidate/1" {
		t.Fatalf("evidence override not applied: %+v", rec)
	}
	if err := rec.Validate(); err != nil {
		t.Fatalf("invalid evidence record: %v", err)
	}
}

func TestAudioExtractorWAVAndStub(t *testing.T) {
	reg := DefaultRegistry()
	wav := buildWAV(1, 8000, 16, 1600)
	res, err := reg.Extract(context.Background(), Input{
		Modality: ModalityAudio, Filename: "tone.wav", Data: wav, Target: "audio-1", SessionID: "sess-a",
	})
	if err != nil {
		t.Fatalf("Extract(WAV): %v", err)
	}
	if res.Modality != ModalityAudio || res.Extractor != "audio" {
		t.Fatalf("result header = %q/%q", res.Modality, res.Extractor)
	}
	if len(res.Items) != 2 || res.Items[0].Kind != "audio.metadata" || res.Items[1].Kind != "audio.stub" {
		t.Fatalf("items = %+v", res.Items)
	}
	if res.Metadata["format"] != "wav" || res.Metadata["channels"] != 1 || res.Metadata["sample_rate"] != 8000 || res.Metadata["bits_per_sample"] != 16 {
		t.Fatalf("metadata = %+v", res.Metadata)
	}
	if res.Metadata["duration_ms"] != int64(100) {
		t.Fatalf("duration_ms = %#v, want int64(100)", res.Metadata["duration_ms"])
	}
	if res.Metadata["bytes"] != len(wav) || res.Metadata["sha256"] != sha256Hex(wav) {
		t.Fatalf("metadata size/hash = %+v", res.Metadata)
	}
	if !strings.Contains(res.Items[1].Text, "duration_ms=100") {
		t.Fatalf("stub text = %q", res.Items[1].Text)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected WAV warnings: %v", res.Warnings)
	}
	checkEvidence(t, res, "multimodal:audio:sha256:"+sha256Hex(wav), "audio-1", "sess-a")

	mp3 := []byte("ID3\x04\x00\x00\x00\x00\x00\x00fake-audio")
	mp3Res, err := reg.Extract(context.Background(), Input{
		Modality: ModalityAudio, Filename: "clip.mp3", Data: mp3, Target: "audio-2", SessionID: "sess-b",
	})
	if err != nil {
		t.Fatalf("Extract(mp3 stub): %v", err)
	}
	if mp3Res.Metadata["format"] != "mp3" {
		t.Fatalf("mp3 format = %v", mp3Res.Metadata["format"])
	}
	if _, ok := mp3Res.Metadata["duration_ms"]; ok {
		t.Fatalf("stub mp3 should not invent duration: %+v", mp3Res.Metadata)
	}
	if len(mp3Res.Warnings) == 0 {
		t.Fatalf("mp3 stub should include a warning")
	}
	if len(mp3Res.Items) != 2 || mp3Res.Items[1].Kind != "audio.stub" {
		t.Fatalf("mp3 items = %+v", mp3Res.Items)
	}
	checkEvidence(t, mp3Res, "multimodal:audio:sha256:"+sha256Hex(mp3), "audio-2", "sess-b")
}

func TestInputFromFileAndResultJSONRoundTrip(t *testing.T) {
	reg := DefaultRegistry()
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	content := "from disk\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp doc: %v", err)
	}
	res, err := reg.Extract(context.Background(), Input{Path: path, Target: "fs-target", SessionID: "fs-session"})
	if err != nil {
		t.Fatalf("Extract(file): %v", err)
	}
	if res.Modality != ModalityDocument || len(res.Items) != 1 || res.Items[0].Text != content {
		t.Fatalf("file extraction = %+v", res)
	}
	if res.Evidence.Target != "fs-target" || res.Evidence.PocRef != "multimodal:document:sha256:"+sha256Hex([]byte(content)) {
		t.Fatalf("file evidence = %+v", res.Evidence)
	}

	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("json.Marshal(result): %v", err)
	}
	var decoded Result
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if decoded.Modality != res.Modality || decoded.Extractor != res.Extractor || decoded.Summary != res.Summary || len(decoded.Items) != 1 {
		t.Fatalf("round-trip mismatch: %+v", decoded)
	}
	if decoded.Evidence != res.Evidence {
		t.Fatalf("evidence round-trip mismatch: %+v vs %+v", decoded.Evidence, res.Evidence)
	}

	if _, err := reg.Extract(context.Background(), Input{Target: "x"}); err == nil {
		t.Fatalf("input without data/path should fail")
	}
}

type mockExtractor struct{}

func (mockExtractor) Name() string           { return "mock" }
func (mockExtractor) Modality() Modality     { return ModalityImage }
func (mockExtractor) Supports(in Input) bool { return inputExt(in) == ".mock" }
func (mockExtractor) Extract(_ context.Context, in Input) (Result, error) {
	data, err := readInput(in)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Summary: "mock summary",
		Items:   []EvidenceItem{{Kind: "mock.item", Text: string(data)}},
	}, nil
}

type invalidExtractor struct {
	name     string
	modality Modality
}

func (e invalidExtractor) Name() string        { return e.name }
func (e invalidExtractor) Modality() Modality  { return e.modality }
func (e invalidExtractor) Supports(Input) bool { return true }
func (e invalidExtractor) Extract(context.Context, Input) (Result, error) {
	return Result{Summary: "invalid"}, nil
}

func TestRegistryCustomExtractorAndErrors(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(mockExtractor{}); err != nil {
		t.Fatalf("Register(mock): %v", err)
	}
	if err := reg.Register(mockExtractor{}); err == nil {
		t.Fatalf("duplicate Register(mock) should fail")
	}
	if err := reg.Register(nil); err == nil {
		t.Fatalf("Register(nil) should fail")
	}
	if err := reg.Register(invalidExtractor{name: "", modality: ModalityImage}); err == nil {
		t.Fatalf("empty extractor name should fail")
	}
	if err := reg.Register(invalidExtractor{name: "video", modality: "video"}); err == nil {
		t.Fatalf("invalid modality should fail")
	}

	ctx := context.Background()
	in := Input{Filename: "scan.mock", Data: []byte("payload"), Target: "t-1", SessionID: "s-1"}
	res, err := reg.Extract(ctx, in)
	if err != nil {
		t.Fatalf("Extract(mock): %v", err)
	}
	if res.Modality != ModalityImage || res.Extractor != "mock" || res.Summary != "mock summary" {
		t.Fatalf("mock result header = %+v", res)
	}
	if len(res.Items) != 1 || res.Items[0].Kind != "mock.item" || res.Items[0].Text != "payload" {
		t.Fatalf("mock items = %+v", res.Items)
	}
	// Registry fills missing evidence with a valid canonical record.
	if res.Evidence.Target != "t-1" || res.Evidence.SessionID != "s-1" || res.Evidence.PocRef != "multimodal:mock:scan.mock" {
		t.Fatalf("mock evidence = %+v", res.Evidence)
	}
	if res.Evidence.Status != evidence.StatusUnverified {
		t.Fatalf("mock evidence status = %q", res.Evidence.Status)
	}
	if err := res.Evidence.Validate(); err != nil {
		t.Fatalf("mock evidence invalid: %v", err)
	}

	named, err := reg.ExtractNamed(ctx, "mock", in)
	if err != nil {
		t.Fatalf("ExtractNamed(mock): %v", err)
	}
	if named.Extractor != "mock" || named.Summary != res.Summary {
		t.Fatalf("ExtractNamed result = %+v", named)
	}
	if _, err := reg.ExtractNamed(ctx, "missing", in); err == nil {
		t.Fatalf("ExtractNamed(missing) should fail")
	}
	if _, err := reg.ExtractNamed(ctx, "mock", Input{Filename: "scan.txt", Data: []byte("x")}); err == nil {
		t.Fatalf("ExtractNamed on unsupported input should fail")
	}
	if _, err := reg.Extract(ctx, Input{Filename: "archive.bin", Data: []byte{0x00, 0x01, 0x02}}); err == nil {
		t.Fatalf("Extract on unsupported input should fail")
	}
}

func buildWAV(channels, sampleRate, bitsPerSample, dataSize int) []byte {
	byteRate := sampleRate * channels * bitsPerSample / 8
	blockAlign := channels * bitsPerSample / 8
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}
