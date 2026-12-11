package storage

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"os"
	"strings"
	"testing"
)

func TestRealMP4RenderRemovalIsAtomicAndKeepsUnknownTasks(t *testing.T) {
	s, c, _, _, project, input := controllerFixture(t, true)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, err := c.CreateExport(ctx, "owner", project, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" || task.OutputAssetID == nil {
		t.Fatal(task, err)
	}
	changes := ProjectAssetChanges{Projects: s.Projects, Originals: s.originals.(*assets.Store)}
	if err = changes.RemoveRender(ctx, "foreign", project, task.ID, task.Revision, fresh); err == nil {
		t.Fatal("foreign owner deleted render")
	}
	if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision-1, fresh); err == nil {
		t.Fatal("stale revision deleted render")
	}
	if _, err = s.db.Exec(`CREATE TRIGGER ignore_render_delete BEFORE DELETE ON video_editor_tasks BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision, fresh); err == nil {
		t.Fatal("ignored task deletion committed")
	}
	if _, err = s.originals.(*assets.Store).Describe(ctx, "owner", *task.OutputAssetID); err != nil {
		t.Fatal("rollback removed original", err)
	}
	if _, err = s.ExportTask(ctx, "owner", project, task.ID); err != nil {
		t.Fatal("rollback removed task", err)
	}
	s.db.Exec(`DROP TRIGGER ignore_render_delete`)
	// A terminal task with unsettled native evidence may not be cleared.
	s.db.Exec(`UPDATE video_go_export_attempts_v1 SET phase='publishing' WHERE task_id=?`, task.ID)
	if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision, fresh); err == nil {
		t.Fatal("unknown result removed")
	}
	s.db.Exec(`UPDATE video_go_export_attempts_v1 SET phase='settled' WHERE task_id=?`, task.ID)
	if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ExportTask(ctx, "owner", project, task.ID); err == nil {
		t.Fatal("task still present")
	}
	if _, err = s.originals.(*assets.Store).Describe(ctx, "owner", *task.OutputAssetID); err == nil {
		t.Fatal("original still visible")
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal("deleted task blocks startup recovery", err)
	}
	// Immutable publication evidence survives source removal, including tombstones.
	var receipt string
	files := c.Publisher.Repository.(*VideoPublicationRepository)
	if err = files.db.QueryRow(`SELECT result FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, "owner", strings.ReplaceAll(task.ID, "-", "")).Scan(&receipt); err != nil || !strings.Contains(receipt, *task.OutputAssetID) {
		t.Fatal("publication receipt lost", err)
	}
}

func TestRenderRemovalWithoutHistoricalReceiptOrOutput(t *testing.T) {
	for _, missing := range []string{"receipt", "asset", "bytes"} {
		t.Run(missing, func(t *testing.T) {
			s, c, _, _, project, input := controllerFixture(t, true)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			task, err := c.CreateExport(ctx, "owner", project, input, fresh)
			if err != nil {
				t.Fatal(err)
			}
			waitVideoExportIdle(t, c)
			task, err = s.ExportTask(ctx, "owner", project, task.ID)
			if err != nil || task.Status != "completed" || task.OutputAssetID == nil {
				t.Fatal(task, err)
			}
			var before string
			if err = s.db.QueryRow(`SELECT document FROM video_editor_timelines WHERE project_id=?`, project).Scan(&before); err != nil {
				t.Fatal(err)
			}
			files := c.Publisher.Repository.(*VideoPublicationRepository)
			switch missing {
			case "receipt":
				_, err = files.db.Exec(`DELETE FROM asset_video_file_write_receipts WHERE request_id=?`, strings.ReplaceAll(task.ID, "-", ""))
			case "asset":
				_, err = files.db.Exec(`DELETE FROM visual_assets WHERE id=?`, *task.OutputAssetID)
			case "bytes":
				file, _, e := s.originals.Content(ctx, "owner", *task.OutputAssetID)
				if e != nil {
					t.Fatal(e)
				}
				path := file.Name()
				file.Close()
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			changes := ProjectAssetChanges{Projects: s.Projects, Originals: s.originals.(*assets.Store)}
			denied := errors.New("authorization expired")
			if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision, func(context.Context) error { return denied }); !errors.Is(err, denied) {
				t.Fatal("cleanup ignored authorization", err)
			}
			if err = changes.RemoveRender(ctx, "foreign", project, task.ID, task.Revision, fresh); err == nil {
				t.Fatal("foreign owner removed task")
			}
			if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision-1, fresh); err == nil {
				t.Fatal("stale revision removed task")
			}
			if err = changes.RemoveRender(ctx, "owner", project, task.ID, task.Revision, fresh); err != nil {
				t.Fatal(err)
			}
			if _, err = s.ExportTask(ctx, "owner", project, task.ID); err == nil {
				t.Fatal("stale task still visible")
			}
			var after string
			if err = s.db.QueryRow(`SELECT document FROM video_editor_timelines WHERE project_id=?`, project).Scan(&after); err != nil || after != before {
				t.Fatal("cleanup changed timeline", err)
			}
			if err = c.RecoverObserved(ctx); err != nil {
				t.Fatal("cleanup broke startup recovery", err)
			}
		})
	}
}
