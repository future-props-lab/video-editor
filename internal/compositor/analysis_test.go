package compositor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/video-editor/internal/document"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSourceTextPixelsAndAudioCandidates(t *testing.T) {
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("requires locked engine environment")
	}
	raw, err := os.ReadFile("testdata/python-analysis.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Text struct {
			Clip          map[string]any
			Width, Height int
			SHA           string `json:"rgba_sha256"`
		}
		Audio AudioResult
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	staging, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(staging, 0700)
	script, _ := filepath.Abs("../../engines/video/engine.py")
	wav, _ := filepath.Abs("testdata/seam.wav")
	e := New(python, script, staging, os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"), originalPort{files: map[string]string{"audio": wav}})
	docRaw, _ := json.Marshal(map[string]any{"tracks": []any{map[string]any{"id": "visual", "name": "Visual", "kind": "visual", "order": 0, "clips": []any{fixture.Text.Clip}}}})
	doc, err := document.Normalize(docRaw)
	if err != nil {
		t.Fatal(err)
	}
	content, err := e.Text(context.Background(), "owner", "project", doc, "text")
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	for y := 0; y < im.Bounds().Dy(); y++ {
		for x := 0; x < im.Bounds().Dx(); x++ {
			p := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
			hash.Write([]byte{p.R, p.G, p.B, p.A})
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != fixture.Text.SHA || im.Bounds().Dx() != fixture.Text.Width || im.Bounds().Dy() != fixture.Text.Height {
		t.Fatal("text pixels differ from source")
	}
	window := document.AudioWindow{AssetID: "audio", DurationUS: 10_000_000, ReferenceEndUS: 3_000_000, SearchEndUS: 9_000_000, Rate: 1}
	result, err := e.Audio(context.Background(), "owner", "project", window)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result, fixture.Audio) {
		t.Fatalf("audio source mismatch: %+v != %+v", result, fixture.Audio)
	}
	e.Originals = originalPort{files: map[string]string{"audio": wav}, foreign: true}
	if _, err = e.Audio(context.Background(), "owner", "project", window); err == nil {
		t.Fatal("foreign audio admitted")
	}
	if _, err = e.Text(context.Background(), "owner", "project", doc, "missing"); err == nil {
		t.Fatal("missing clip admitted")
	}
	entries, _ := os.ReadDir(staging)
	if len(entries) != 0 {
		t.Fatal("analysis staging leaked")
	}
}
