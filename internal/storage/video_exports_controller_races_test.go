package storage

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type revokeAfterOriginalStage struct {
	inner     exporting.OriginalStager
	revoked   *atomic.Bool
	discarded *atomic.Bool
}
type observedOriginalLease struct {
	exporting.OriginalLease
	discarded *atomic.Bool
}

func (l observedOriginalLease) DiscardKnownRollback(ctx context.Context) error {
	err := l.OriginalLease.DiscardKnownRollback(ctx)
	if err == nil {
		l.discarded.Store(true)
	}
	return err
}
func (s revokeAfterOriginalStage) Prepare(ctx context.Context, scope exporting.StageRequest, file *os.File) (exporting.OriginalLease, error) {
	lease, err := s.inner.Prepare(ctx, scope, file)
	if err != nil {
		return nil, err
	}
	s.revoked.Store(true)
	return observedOriginalLease{lease, s.discarded}, nil
}
func TestActualVideoControllerRejectsSecondFreshAfterOriginalStageWithoutUnknownTask(t *testing.T) {
	s, c, _, renderer, project, input := controllerFixture(t, true)
	var revoked, discarded atomic.Bool
	c.Publisher.Stager = revokeAfterOriginalStage{c.Publisher.Stager, &revoked, &discarded}
	task, err := c.CreateExport(context.Background(), "owner", project, input, func(context.Context) error {
		if revoked.Load() {
			return errors.New("synthetic authorization revoked after actual staging")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "failed" || result.OutputAssetID != nil {
		t.Fatal("known pre-SQL rejection became unknown", result, err)
	}
	var phase string
	if err = s.db.QueryRow(`SELECT phase FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&phase); err != nil || phase != "settled" {
		t.Fatal(phase, err)
	}
	if !discarded.Load() || renderer.calls.Load() != 1 {
		t.Fatal("actual staged original cleanup not confirmed", discarded.Load(), renderer.calls.Load())
	}
	if err = c.RecoverObserved(context.Background()); err != nil {
		t.Fatal(err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("rejected publication rerendered")
	}
}

type issueCancelGate struct {
	*VideoExportStore
	entered, release, committed, cancelReturn chan struct{}
	uncancelled                               atomic.Bool
}
type gatedOwnedExport struct {
	exporting.OwnedExport
	gate *issueCancelGate
}

func (h gatedOwnedExport) Issue(ctx context.Context, fresh func(context.Context) error) (exporting.Request, error) {
	close(h.gate.entered)
	<-h.gate.release
	h.gate.uncancelled.Store(ctx.Err() == nil)
	return h.OwnedExport.Issue(ctx, fresh)
}
func (g *issueCancelGate) AdmitOwnedExport(ctx context.Context, owner, project string, input exporting.CreateInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	task, owned, err := g.VideoExportStore.AdmitOwnedExport(ctx, owner, project, input, fresh)
	if owned == nil {
		return task, nil, err
	}
	return task, gatedOwnedExport{owned, g}, err
}
func (g *issueCancelGate) RequestExportCancel(ctx context.Context, owner, project, task string, fresh func(context.Context) error) (exporting.Task, error) {
	result, err := g.VideoExportStore.RequestExportCancel(ctx, owner, project, task, fresh)
	if err != nil {
		return result, err
	}
	close(g.committed)
	<-g.cancelReturn
	return result, nil
}
func TestVideoControllerQueuedCancelCommitBeforeContextCancelSettlesWithoutIssue(t *testing.T) {
	s, c, _, renderer, project, input := controllerFixture(t, false)
	blocked := &blockedVideoRenderer{started: make(chan struct{})}
	renderer.renderer = blocked
	gate := &issueCancelGate{VideoExportStore: s, entered: make(chan struct{}), release: make(chan struct{}), committed: make(chan struct{}), cancelReturn: make(chan struct{})}
	c.Repository = gate
	fresh := func(context.Context) error { return nil }
	task, err := c.CreateExport(context.Background(), "owner", project, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Issue gate not entered")
	}
	cancelled := make(chan error, 1)
	go func() {
		_, err := c.CancelExport(context.Background(), "owner", project, task.ID, fresh)
		cancelled <- err
	}()
	select {
	case <-gate.committed:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel SQL not committed")
	}
	close(gate.release)
	waitVideoExportIdle(t, c)
	close(gate.cancelReturn)
	if err = <-cancelled; err != nil {
		t.Fatal(err)
	}
	result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "cancelled" || !gate.uncancelled.Load() || blocked.calls.Load() != 0 {
		t.Fatal(result, gate.uncancelled.Load(), blocked.calls.Load(), err)
	}
}

type unknownIssueRepository struct{ *VideoExportStore }
type unknownIssueHandle struct{ exporting.OwnedExport }

func (h unknownIssueHandle) Issue(ctx context.Context, fresh func(context.Context) error) (exporting.Request, error) {
	if _, err := h.OwnedExport.Issue(ctx, fresh); err != nil {
		return exporting.Request{}, err
	}
	return exporting.Request{}, &exporting.IssueOutcomeUnknown{Cause: &sqlite.CommitError{Cause: context.Canceled}}
}
func (r unknownIssueRepository) AdmitOwnedExport(ctx context.Context, owner, project string, input exporting.CreateInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	task, owned, err := r.VideoExportStore.AdmitOwnedExport(ctx, owner, project, input, fresh)
	if owned == nil {
		return task, nil, err
	}
	return task, unknownIssueHandle{owned}, err
}
func TestVideoControllerUnknownIssueCommitWithCancelledCauseRemainsUnknown(t *testing.T) {
	s, c, _, renderer, project, input := controllerFixture(t, false)
	blocked := &blockedVideoRenderer{started: make(chan struct{})}
	renderer.renderer = blocked
	c.Repository = unknownIssueRepository{s}
	task, err := c.CreateExport(context.Background(), "owner", project, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "running" || blocked.calls.Load() != 0 {
		t.Fatal("unknown COMMIT became cancellation", result, err)
	}
	var phase string
	if err = s.db.QueryRow(`SELECT phase FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&phase); err != nil || phase != "unknown" {
		t.Fatal(phase, err)
	}
	if err = c.RecoverObserved(context.Background()); err == nil {
		t.Fatal("unknown Issue COMMIT was replayed/settled")
	}
}

func TestVideoQueuedCancellationStillRejectsChangedFrozenBinding(t *testing.T) {
	s := videoExportFixture(t)
	project, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, owned, err := s.AdmitExport(ctx, "owner", project.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RequestExportCancel(ctx, "owner", project.ID, task.ID, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE video_render_dispatches SET frozen='{}' WHERE task_id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Issue(ctx, fresh); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("changed binding was mistaken for known queued cancellation", err)
	}
}
func TestVideoOwnedIssueWrapsActualDeferredCommitFailure(t *testing.T) {
	s := videoExportFixture(t)
	project, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	_, owned, err := s.AdmitExport(ctx, "owner", project.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TABLE synthetic_export_parent(id TEXT PRIMARY KEY);CREATE TABLE synthetic_export_deferred(id TEXT REFERENCES synthetic_export_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER ambiguous_issue AFTER UPDATE ON video_go_export_attempts_v1 WHEN NEW.phase='issued' BEGIN INSERT INTO synthetic_export_deferred(id) VALUES('missing'); END`); err != nil {
		t.Fatal(err)
	}
	_, err = owned.Issue(ctx, fresh)
	var unknown *exporting.IssueOutcomeUnknown
	var sqlCommit *sqlite.CommitError
	if !errors.As(err, &unknown) || !errors.As(err, &sqlCommit) {
		t.Fatal("actual COMMIT uncertainty lost its execution-port classification", err)
	}
	if _, err = owned.Issue(ctx, fresh); err == nil {
		t.Fatal("unknown Issue was reissued")
	}
}
