package storage

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

type uncertainExportRenderer struct{ calls atomic.Int32 }

func (r *uncertainExportRenderer) Render(context.Context, string, string, exporting.Request, *os.File) (exporting.Output, error) {
	r.calls.Add(1)
	return exporting.Output{}, errors.Join(context.Canceled, process.ErrDuplexCleanup)
}

func TestUnconfirmedRendererCleanupNeverSettlesAsCancelledOrReplays(t *testing.T) {
	s, c, _, _, project, input := controllerFixture(t, false)
	renderer := &uncertainExportRenderer{}
	c.Engine = renderer
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, err := c.CreateExport(ctx, "owner", project, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for c.Active() != 0 {
		select {
		case <-deadline:
			t.Fatal("job did not retire")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	current, err := s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || current.Status != "running" {
		t.Fatal("unconfirmed cleanup became terminal", current, err)
	}
	var phase string
	if err = s.db.QueryRow(`SELECT phase FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&phase); err != nil || phase != "unknown" {
		t.Fatal("unknown cleanup evidence missing", phase, err)
	}
	if err = c.RecoverObserved(ctx); err == nil {
		t.Fatal("restart fabricated a confirmed result")
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("recovery replayed unknown renderer", renderer.calls.Load())
	}
}
