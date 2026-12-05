package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/future-props-lab/video-editor/internal/project"
	timelinecase "github.com/future-props-lab/video-editor/internal/usecase/timeline"
)

func exportProject(t *testing.T, s *Projects) (project.Project, exporting.CreateInput) {
	t.Helper()
	p := timelineProject(t, s)
	_, err := (timelinecase.Service{Repository: s, Media: s}).Execute(context.Background(), "owner", p.ID, timelineCommand(t, addColorCommand), func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	input := exporting.PreviewInput{Expected: 1, Preset: "720p30"}
	preview, err := s.ExportPreview(context.Background(), "owner", p.ID, input)
	if err != nil || !preview.Ready || preview.Frames != 30 {
		t.Fatal(preview, err)
	}
	return p, exporting.CreateInput{PreviewInput: input, RequestID: "render-once", Fingerprint: preview.Fingerprint}
}
func TestVideoExportAdmissionBindsOriginalTimelineAndReplaysWithoutExecution(t *testing.T) {
	s := fixture(t)
	p, input := exportProject(t, s)
	ctx := context.Background()
	fresh := func(ctx context.Context) error { _, err := s.Get(ctx, "owner", p.ID); return err }
	task, owned, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil || owned == nil || task.Status != "queued" {
		t.Fatal(task, err)
	}
	if _, err = json.Marshal(owned); err == nil {
		t.Fatal("live execution capability serialized")
	}
	if _, err = s.ExportTask(ctx, "other", p.ID, task.ID); err == nil {
		t.Fatal("other account read task")
	}
	changed := input
	changed.Expected = 0
	changed.Preset = "1080p60"
	again, extra, err := s.AdmitExport(ctx, "owner", p.ID, changed, fresh)
	if err != nil || extra != nil || again.ID != task.ID {
		t.Fatal("source request replay created another execution", again, err)
	}
	restarted := NewProjects(s.db, s.References, s.Files)
	if _, extra, err = restarted.AdmitExport(ctx, "owner", p.ID, input, fresh); err != nil || extra != nil {
		t.Fatal("restart re-adopted queued work", err)
	}
	changed = input
	changed.RequestID = "render-stale"
	changed.Expected = 0
	if _, _, err = s.AdmitExport(ctx, "owner", p.ID, changed, fresh); err == nil {
		t.Fatal("stale timeline admitted")
	}
	changed = input
	changed.RequestID = "render-invalid-fingerprint"
	changed.Fingerprint = strings.Repeat("f", 64)
	if _, _, err = s.AdmitExport(ctx, "owner", p.ID, changed, fresh); err == nil {
		t.Fatal("changed preflight admitted")
	}
	result, err := owned.Issue(ctx, fresh)
	if err != nil || result.EndUS != 1000000 || !strings.Contains(string(result.Document), "#000000") {
		t.Fatal(result, err)
	}
	issued, err := s.ExportTask(ctx, "owner", p.ID, task.ID)
	if err != nil || issued.Status != "running" || issued.Progress != 1 || issued.Revision != 1 {
		t.Fatal(issued, err)
	}
	if _, err = owned.Issue(ctx, fresh); err == nil {
		t.Fatal("live attempt issued twice")
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks WHERE project_id=?`, p.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
func TestConcurrentVideoAdmissionAndClaimReturnOneLiveOwner(t *testing.T) {
	s := fixture(t)
	p, input := exportProject(t, s)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	type result struct {
		task   ExportTask
		handle *OwnedVideoExport
		err    error
	}
	channel := make(chan result, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			task, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
			channel <- result{task, handle, err}
		})
	}
	group.Wait()
	close(channel)
	var owned *OwnedVideoExport
	var identity string
	owners := 0
	for result := range channel {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if identity == "" {
			identity = result.task.ID
		}
		if result.task.ID != identity {
			t.Fatal("same request created multiple tasks")
		}
		if result.handle != nil {
			owned = result.handle
			owners++
		}
	}
	if owners != 1 {
		t.Fatal("same request received multiple owners", owners)
	}
	claims := make(chan error, 8)
	for range 8 {
		group.Go(func() { _, err := owned.Issue(ctx, fresh); claims <- err })
	}
	group.Wait()
	close(claims)
	success := 0
	for err := range claims {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("same live owner issued multiple times", success)
	}
}
func TestVideoExportAdmissionAndIssueDoNotAcknowledgeIgnoredSQL(t *testing.T) {
	for _, stage := range []string{"admission", "issue"} {
		t.Run(stage, func(t *testing.T) {
			s := fixture(t)
			p, input := exportProject(t, s)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			if stage == "admission" {
				if _, err := s.db.Exec(`CREATE TRIGGER ignore_export BEFORE INSERT ON video_render_dispatches BEGIN SELECT RAISE(IGNORE); END`); err != nil {
					t.Fatal(err)
				}
				if _, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh); err == nil || handle != nil {
					t.Fatal("half admission acknowledged", err)
				}
				var tasks, dispatch int
				s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&tasks)
				s.db.QueryRow(`SELECT count(*) FROM video_render_dispatches`).Scan(&dispatch)
				if tasks != 0 || dispatch != 0 {
					t.Fatal("half admission remained", tasks, dispatch)
				}
				return
			}
			task, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec(`CREATE TRIGGER ignore_export BEFORE UPDATE ON video_editor_tasks BEGIN SELECT RAISE(IGNORE); END`); err != nil {
				t.Fatal(err)
			}
			if _, err = handle.Issue(ctx, fresh); err == nil {
				t.Fatal("ignored issue acknowledged")
			}
			if _, err = s.db.Exec(`DROP TRIGGER ignore_export`); err != nil {
				t.Fatal(err)
			}
			if _, err = handle.Issue(ctx, fresh); err == nil {
				t.Fatal("uncertain claim automatically reissued")
			}
			loaded, err := s.ExportTask(ctx, "owner", p.ID, task.ID)
			if err != nil || loaded.Status != "queued" || loaded.Revision != 0 {
				t.Fatal(loaded, err)
			}
		})
	}
}
func TestVideoExportClaimChecksFreshAuthorizationAndExactStoredBinding(t *testing.T) {
	for _, mode := range []string{"revoked", "dispatch", "snapshot", "payload"} {
		t.Run(mode, func(t *testing.T) {
			s := fixture(t)
			p, input := exportProject(t, s)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			task, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "revoked":
				fresh = func(context.Context) error { return errors.New("synthetic revoked") }
			case "dispatch":
				_, err = s.db.Exec(`UPDATE video_render_dispatches SET frozen='{}' WHERE task_id=?`, task.ID)
			case "snapshot":
				_, err = s.db.Exec(`UPDATE video_editor_tasks SET snapshot_document='{}' WHERE id=?`, task.ID)
			case "payload":
				_, err = s.db.Exec(`UPDATE video_editor_tasks SET request_payload='{}' WHERE id=?`, task.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = handle.Issue(ctx, fresh); err == nil {
				t.Fatal("claim ignored changed account or frozen facts")
			}
			loaded, err := s.ExportTask(ctx, "owner", p.ID, task.ID)
			if err != nil || loaded.Status != "queued" {
				t.Fatal(loaded, err)
			}
		})
	}
	// An imported-looking queued row and its dispatch remain readable, but a
	// zero-value public handle carries no execution authority.
	var invalid OwnedVideoExport
	if _, err := invalid.Issue(context.Background(), func(context.Context) error { return nil }); err == nil {
		t.Fatal("reconstructed handle issued work")
	} else {
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 403 {
			t.Fatal(err)
		}
	}
}

func TestVideoExportReopenRetainsFrozenReceiptWithoutRecreatingLiveAuthority(t *testing.T) {
	s := fixture(t)
	p, input := exportProject(t, s)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil || handle == nil {
		t.Fatal(err)
	}
	var sequence int
	var name, path string
	if err = s.db.QueryRow(`PRAGMA database_list`).Scan(&sequence, &name, &path); err != nil {
		t.Fatal(err)
	}
	var before string
	if err = s.db.QueryRow(`SELECT frozen FROM video_render_dispatches WHERE task_id=?`, task.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restarted := NewProjects(reopened, nil, nil)
	read, err := restarted.ExportTask(ctx, "owner", p.ID, task.ID)
	if err != nil || read.Status != "queued" {
		t.Fatal(read, err)
	}
	again, adopted, err := restarted.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil || adopted != nil || again.ID != task.ID {
		t.Fatal("disk reopen recreated execution authority", again, err)
	}
	var after string
	if err = reopened.QueryRow(`SELECT frozen FROM video_render_dispatches WHERE task_id=?`, task.ID).Scan(&after); err != nil || after != before {
		t.Fatal("reopen rewrote original dispatch", err)
	}
	if _, err = handle.Issue(ctx, fresh); err == nil {
		t.Fatal("old closed store handle became a new execution")
	}
}
