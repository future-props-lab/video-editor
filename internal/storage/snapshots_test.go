package storage

import (
	"archive/zip"
	"context"
	"encoding/json"
	"github.com/future-props-lab/video-editor/internal/document"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotExportImportRemapsOriginalsAndRecoversCommittedDecision(t *testing.T) {
	changes, h, files, _ := projectAssetChangesFixture(t)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	temp, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temp, 0700)
	s := Snapshots{Projects: changes.Projects, Originals: files, Temporary: temp}
	before, err := s.Projects.TimelineSnapshot(ctx, h.plan.Owner, h.plan.Project)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	json.Unmarshal(before.Document, &value)
	value["assetOrganization"] = map[string]any{"rootAssetIds": []string{h.plan.Descriptor.AssetID}, "folders": []any{}}
	raw, _ := json.Marshal(value)
	doc, err := document.Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = doc.JSON()
	s.Projects.db.Exec(`UPDATE video_editor_timelines SET document=? WHERE project_id=?`, string(raw), h.plan.Project)
	archive, _, err := s.Export(ctx, h.plan.Owner, h.plan.Project, fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	parsed, err := ParseSnapshot(ctx, archive)
	if err != nil || len(parsed.Payload.Assets) != 1 {
		t.Fatal(parsed, err)
	}
	imported, err := s.Import(ctx, h.plan.Owner, archive, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Project.ID == h.plan.Project || len(imported.Assets) != 1 || imported.Assets[0] == h.plan.Descriptor.AssetID {
		t.Fatal("source identity reused", imported)
	}
	got, err := s.Projects.Timeline(ctx, h.plan.Owner, imported.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	remapped, err := document.Normalize(got.Document)
	if err != nil {
		t.Fatal(err)
	}
	ids := remapped.ReferenceIDs()
	if len(ids) != 1 || ids[0] != imported.Assets[0] {
		t.Fatal("organization remap failed", ids)
	}
	original, _, err := files.Content(ctx, h.plan.Owner, h.plan.Descriptor.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := io.ReadAll(original)
	original.Close()
	copy, _, err := files.Content(ctx, h.plan.Owner, imported.Assets[0])
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := io.ReadAll(copy)
	copy.Close()
	if hashBytes(source) != hashBytes(actual) {
		t.Fatal("snapshot changed original")
	}
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	s.Projects.db.QueryRow(`SELECT count(*) FROM video_editor_projects WHERE id=?`, imported.Project.ID).Scan(&count)
	if count != 1 {
		t.Fatal("recovery duplicated import")
	}
	// Simulate source completion failure after the archive's publish receipt.
	s.Projects.db.Exec(`CREATE TRIGGER ignore_snapshot_project BEFORE INSERT ON video_editor_projects BEGIN SELECT RAISE(IGNORE); END`)
	archive.Seek(0, 0)
	if _, err = s.Import(ctx, h.plan.Owner, archive, fresh); err == nil {
		t.Fatal("ignored source publication succeeded")
	}
	s.Projects.db.Exec(`DROP TRIGGER ignore_snapshot_project`)
	if err = s.Recover(ctx); err != nil {
		t.Fatal("committed decision recovery failed", err)
	}
	s.Projects.db.QueryRow(`SELECT count(*) FROM video_import_batches WHERE state='published'`).Scan(&count)
	if count != 2 {
		t.Fatal("missing recovered import", count)
	}
	if _, _, err = s.Export(ctx, "foreign", h.plan.Project, fresh); err == nil {
		t.Fatal("foreign snapshot exported")
	}
}
func TestSnapshotRejectsTraversalAndCaseCollisionsBeforeWritingBusinessState(t *testing.T) {
	for _, names := range [][]string{{"../project.json", "manifest.json"}, {"project.json", "PROJECT.JSON"}, {"/manifest.json"}} {
		file, err := os.CreateTemp(t.TempDir(), "bad.zip")
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(file)
		for _, name := range names {
			entry, _ := z.Create(name)
			entry.Write([]byte(`{}`))
		}
		z.Close()
		file.Seek(0, 0)
		if _, err = ParseSnapshot(context.Background(), file); err == nil {
			t.Fatal("unsafe archive accepted", names)
		}
		file.Close()
	}
}
