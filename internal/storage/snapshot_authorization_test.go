package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/project"
)

func TestSnapshotImportRechecksAuthorityInsideDecisionTransaction(t *testing.T) {
	ctx := t.Context()
	projects := fixture(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := Snapshots{Projects: projects, Originals: projects.Files.(*assets.Store), Temporary: dir}
	allow := func(context.Context) error { return nil }
	created, err := (project.Service{Repository: projects}).Create(ctx, "owner", "initial", project.CreateInput{Title: "Source"}, allow)
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := s.Export(ctx, "owner", created.ID, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// The fixture has one project connection and no competing workers. Simulate
	// revocation while waiting for the writer, observable only after acquisition.
	revoked := errors.New("permission revoked")
	fresh := func(context.Context) error {
		if projects.db.Stats().InUse != 0 {
			return revoked
		}
		return nil
	}
	if _, err := s.Import(ctx, "owner", f, fresh); !errors.Is(err, revoked) {
		t.Fatalf("import decision: %v", err)
	}
	var discarded int
	if err := projects.db.QueryRow("SELECT COUNT(*) FROM video_import_batches WHERE state='discarded'").Scan(&discarded); err != nil || discarded != 1 {
		t.Fatalf("discarded=%d, err=%v", discarded, err)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := projects.List(ctx, "owner"); err != nil || len(got) != 1 || got[0].ID != created.ID {
		t.Fatalf("unexpected projects after recovery: %v, %v", got, err)
	}
	if _, err := s.Import(ctx, "owner", f, allow); err != nil {
		t.Fatal(err)
	}
	if got, err := projects.List(ctx, "owner"); err != nil || len(got) != 2 {
		t.Fatalf("authorized retry: %v, %v", got, err)
	}
}
