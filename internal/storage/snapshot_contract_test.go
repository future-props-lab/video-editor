package storage

import (
	"archive/zip"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/projectarchive"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A well-formed ZIP may still have an invalid v1 envelope. Changing the
// manifest must not let a cleaned path refer to a different archive member.
func TestSnapshotChecksEnvelopeBeforeAdmission(t *testing.T) {
	changes, h, files, _ := projectAssetChangesFixture(t)
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(temp, 0700); err != nil {
		t.Fatal(err)
	}
	s := Snapshots{Projects: changes.Projects, Originals: files, Temporary: temp}
	f, _, err := s.Export(t.Context(), h.plan.Owner, h.plan.Project, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*projectarchive.Manifest)
	}{
		{"non-object provenance", func(m *projectarchive.Manifest) { m.Source = json.RawMessage("null") }},
		{"path alias", func(m *projectarchive.Manifest) { m.Assets[0].Path = "assets/../" + m.Assets[0].Path }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := os.CreateTemp(temp, "invalid-")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			writer := zip.NewWriter(out)
			for _, entry := range zr.File {
				if entry.Name != "manifest.json" {
					if err = writer.Copy(entry); err != nil {
						t.Fatal(err)
					}
					continue
				}
				src, err := entry.Open()
				if err != nil {
					t.Fatal(err)
				}
				var manifest projectarchive.Manifest
				raw, err := io.ReadAll(src)
				src.Close()
				if err != nil || json.Unmarshal(raw, &manifest) != nil || len(manifest.Assets) != 1 {
					t.Fatal(err, "manifest")
				}
				tc.change(&manifest)
				dest, err := writer.Create(entry.Name)
				if err != nil {
					t.Fatal(err)
				}
				if err = json.NewEncoder(dest).Encode(manifest); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := ParseSnapshot(t.Context(), out); err == nil {
				t.Fatal("invalid envelope accepted")
			}
		})
	}
}
