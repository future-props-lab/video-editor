package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"testing"
)

func TestProjectRemovalHidesPublicProjectPreservesReceiptsAndRecovers(t *testing.T) {
	s, c, _, _, project, input := controllerFixture(t, true)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, err := c.CreateExport(ctx, "owner", project, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.OutputAssetID == nil {
		t.Fatal(task, err)
	}
	remove := ProjectRemovals{Projects: s.Projects, Originals: s.originals.(*assets.Store)}
	if err = remove.RemoveProject(ctx, "foreign", project, 0, fresh); err == nil {
		t.Fatal("foreign deletion")
	}
	s.db.Exec(`UPDATE video_go_export_attempts_v1 SET phase='publishing' WHERE task_id=?`, task.ID)
	if err = remove.RemoveProject(ctx, "owner", project, 0, fresh); err == nil {
		t.Fatal("unknown publication cleared")
	}
	s.db.Exec(`UPDATE video_go_export_attempts_v1 SET phase='settled' WHERE task_id=?`, task.ID)
	s.db.Exec(`CREATE TRIGGER ignore_project_tombstone BEFORE INSERT ON video_go_project_removals_v1 BEGIN SELECT RAISE(IGNORE); END`)
	if err = remove.RemoveProject(ctx, "owner", project, 0, fresh); err == nil {
		t.Fatal("ignored source write accepted")
	}
	s.db.Exec(`DROP TRIGGER ignore_project_tombstone`)
	if _, err = s.Get(ctx, "owner", project); err != nil {
		t.Fatal("rollback hid project", err)
	}
	if err = remove.RemoveProject(ctx, "owner", project, 0, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(ctx, "owner", project); err == nil {
		t.Fatal("deleted project readable")
	}
	items, err := s.List(ctx, "owner")
	if err != nil || len(items) != 0 {
		t.Fatal("deleted project listed", err)
	}
	if _, err = s.originals.(*assets.Store).Describe(ctx, "owner", *task.OutputAssetID); err == nil {
		t.Fatal("deleted project original visible")
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal("private task recovery failed after removal", err)
	}
	if err = remove.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks WHERE id=?`, task.ID).Scan(&count)
	if count != 1 {
		t.Fatal("private source receipts removed")
	}
	var p exporting.Task
	p, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || p.Status != "completed" {
		t.Fatal("archived private task changed", err)
	}
}
