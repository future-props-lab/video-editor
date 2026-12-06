package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"sync"
	"testing"
)

func TestRealPreviewIsPrivateVersionedAndSurvivesRecoveryWithoutRerender(t *testing.T) {
	s, c, journal, counted, project, _ := controllerFixture(t, true)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	in := exporting.OperationInput{Kind: "preview_render", Body: json.RawMessage(`{"expectedRevision":1,"requestId":"preview-native-once"}`)}
	task, err := c.CreateOperation(ctx, "owner", project, in, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" || task.OutputAssetID != nil {
		t.Fatal(task, err)
	}
	var n int
	if err = s.db.QueryRow(`SELECT count(*) FROM video_editor_asset_metadata WHERE project_id=?`, project).Scan(&n); err != nil || n != 0 {
		t.Fatal("preview published user asset", n, err)
	}
	out, err := s.PreviewOutput(ctx, "owner", project, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	file, err := journal.ReadCache(ctx, task.ID, out)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	again, err := c.CreateOperation(ctx, "owner", project, in, fresh)
	if err != nil || again.ID != task.ID {
		t.Fatal("preview duplicate", err)
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal(err)
	}
	if counted.calls.Load() != 1 {
		t.Fatal("cache rerendered")
	}
	file, err = journal.ReadCache(ctx, task.ID, out)
	if err != nil {
		t.Fatal("recovery deleted cache", err)
	}
	file.Close()
	if _, err = s.db.Exec(`CREATE TRIGGER ignore_preview_clear BEFORE UPDATE ON video_editor_tasks WHEN OLD.kind='preview_render' BEGIN SELECT RAISE(IGNORE); END;`); err != nil {
		t.Fatal(err)
	}
	if err = s.ClearPreviews(ctx, "owner", project, fresh); err == nil {
		t.Fatal("ignored cache retirement accepted")
	}
	s.db.Exec(`DROP TRIGGER ignore_preview_clear`)
	s.db.Exec(`UPDATE video_editor_timelines SET revision=revision+1 WHERE project_id=?`, project)
	if _, err = s.PreviewOutput(ctx, "owner", project, task.ID); err == nil {
		t.Fatal("stale preview served")
	}
	if err = s.ClearPreviews(ctx, "owner", project, fresh); err != nil {
		t.Fatal(err)
	}
	items, err := s.Previews(ctx, "owner", project)
	if err != nil || len(items) != 0 {
		t.Fatal("retired preview visible", err)
	}
	if _, err = s.PreviewTask(ctx, "foreign", project, task.ID); err == nil {
		t.Fatal("foreign preview read")
	}
}

func TestConcurrentPreviewRequestsDeduplicateOneFrozenSnapshot(t *testing.T) {
	s, _, _, _, project, _ := controllerFixture(t, false)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	var wg sync.WaitGroup
	type result struct {
		id    string
		owned bool
		err   error
	}
	results := make(chan result, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{"expectedRevision": 1, "requestId": fmt.Sprintf("preview-concurrent-%d", i)})
			task, owned, err := s.AdmitOperation(ctx, "owner", project, exporting.OperationInput{Kind: "preview_render", Body: body}, fresh)
			results <- result{task.ID, owned != nil, err}
		}(i)
	}
	wg.Wait()
	close(results)
	id := ""
	ownedCount := 0
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if id == "" {
			id = r.id
		}
		if r.id != id {
			t.Fatal("duplicate snapshot admission", r.id, id)
		}
		if r.owned {
			ownedCount++
		}
	}
	if ownedCount != 1 {
		t.Fatal("unexpected live controllers", ownedCount)
	}
}
