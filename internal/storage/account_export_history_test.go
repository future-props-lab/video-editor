package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/video-editor/internal/exporting"
)

func TestAccountTransferArchivesExactExportEvidenceWithoutReplay(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "tampered"}[tamper], func(t *testing.T) {
			ctx := context.Background()
			store, _, assetsRoot := videoExportFixtureWithAssets(t)
			p, input := exportProject(t, store.Projects)
			task, handle, err := store.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			raw, err := handle.Receipt(exporting.Observation{Phase: "failed", Problem: "retained test failure"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`UPDATE video_go_export_attempts_v1 SET phase='failed' WHERE task_id=?`, task.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`UPDATE video_editor_tasks SET status='failed' WHERE id=?`, task.ID); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(assetsRoot)
			rendering := filepath.Join(root, "rendering")
			journal, err := exporting.NewFileJournal(rendering)
			if err != nil {
				t.Fatal(err)
			}
			if err = journal.Save(ctx, task.ID, raw); err != nil {
				t.Fatal(err)
			}
			journal.Close()
			if tamper {
				if _, err = store.db.Exec(`UPDATE video_go_export_attempts_v1 SET binding_sha256='changed' WHERE task_id=?`, task.ID); err != nil {
					t.Fatal(err)
				}
			}
			err = ArchiveAccountExportHistory(ctx, store.db, root, "owner", "receiver")
			if tamper {
				if err == nil {
					t.Fatal("accepted changed private evidence")
				}
				if _, err = os.Stat(filepath.Join(rendering, ".go-video-export-v1", task.ID+".json")); err != nil {
					t.Fatal("failed validation changed original", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			entries, err := filepath.Glob(filepath.Join(rendering, ".go-video-export-history-*", task.ID+".json"))
			if err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
			archived, err := os.ReadFile(entries[0])
			if err != nil || string(archived) != string(raw) {
				t.Fatal("original evidence changed", err)
			}
			active, err := exporting.NewFileJournal(rendering)
			if err != nil {
				t.Fatal(err)
			}
			defer active.Close()
			calls := 0
			if err = active.Walk(ctx, func(string, []byte) error { calls++; return nil }); err != nil || calls != 0 {
				t.Fatal("archived task would replay", calls, err)
			}
		})
	}
}
