package compositor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/document"
)

type originalPort struct {
	files   map[string]string
	foreign bool
}

func (p originalPort) Content(ctx context.Context, owner, id string) (*os.File, assets.Asset, error) {
	file, err := os.Open(p.files[id])
	if err != nil {
		return nil, assets.Asset{}, err
	}
	stat, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, assets.Asset{}, err
	}
	project := "project"
	if p.foreign {
		project = "another-project"
	}
	return file, assets.Asset{ID: id, OwnerID: owner, VideoProjectID: sql.NullString{String: project, Valid: true}, ByteSize: stat.Size()}, nil
}

func TestExtractedCompositorMatchesArchivedPixels(t *testing.T) {
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("set FPL_VIDEO_ENGINE_PYTHON to the locked compositor environment")
	}
	script, err := filepath.Abs("../../engines/video/engine.py")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/python-frames.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Document json.RawMessage
		Time     int64 `json:"time_us"`
		Width    int
		Compare  string
		Files    map[string]string
		SHA      string `json:"rgba_sha256"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			staging, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			os.Chmod(staging, 0700)
			files := map[string]string{}
			for id, name := range c.Files {
				files[id], err = filepath.Abs(filepath.Join("testdata", name))
				if err != nil {
					t.Fatal(err)
				}
			}
			doc, err := document.Normalize(c.Document)
			if err != nil {
				t.Fatal(err)
			}
			engine := New(python, script, staging, os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"), originalPort{files: files})
			content, err := engine.Frame(context.Background(), "owner", "project", doc, c.Time, c.Width, c.Compare)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := png.Decode(bytes.NewReader(content))
			if err != nil {
				t.Fatal(err)
			}
			hash := sha256.New()
			for y := 0; y < frame.Bounds().Dy(); y++ {
				for x := 0; x < frame.Bounds().Dx(); x++ {
					p := color.NRGBAModel.Convert(frame.At(x, y)).(color.NRGBA)
					_, _ = hash.Write([]byte{p.R, p.G, p.B, p.A})
				}
			}
			if hex.EncodeToString(hash.Sum(nil)) != c.SHA {
				t.Fatal("archived compositor pixel difference")
			}
			if len(files) > 0 {
				engine.Originals = originalPort{files: files, foreign: true}
				if _, err := engine.Frame(context.Background(), "owner", "project", doc, c.Time, c.Width, c.Compare); err == nil {
					t.Fatal("foreign project original reached engine")
				}
			}
			entries, err := os.ReadDir(staging)
			if err != nil || len(entries) != 0 {
				t.Fatal("frame staging not removed", err)
			}
		})
	}
}
