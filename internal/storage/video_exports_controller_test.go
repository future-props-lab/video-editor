package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/future-props-lab/video-editor/internal/schema"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type countedVideoRenderer struct {
	renderer exporting.Renderer
	calls    atomic.Int32
}

func (r *countedVideoRenderer) Render(ctx context.Context, owner, project string, request exporting.Request, file *os.File) (exporting.Output, error) {
	r.calls.Add(1)
	return r.renderer.Render(ctx, owner, project, request, file)
}

type lostVideoPublication struct {
	exporting.PublicationRepository
	calls atomic.Int32
}

func (r *lostVideoPublication) Publish(ctx context.Context, scope exporting.StageRequest, record assets.Asset) (exporting.PublishedFile, bool, error) {
	r.calls.Add(1)
	_, _, err := r.PublicationRepository.Publish(ctx, scope, record)
	if err != nil {
		return exporting.PublishedFile{}, false, err
	}
	return exporting.PublishedFile{}, false, errors.New("synthetic commit acknowledgement loss")
}
func controllerFixture(t *testing.T, realEngine bool) (*VideoExportStore, *exporting.Controller, *exporting.FileJournal, *countedVideoRenderer, string, exporting.CreateInput) {
	t.Helper()
	s, filesDB, assetsRoot := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	rendering := filepath.Join(filepath.Dir(assetsRoot), "rendering")
	if err := os.Mkdir(rendering, 0700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	journal, err := exporting.NewFileJournal(rendering)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.Close() })
	repo, err := NewVideoPublicationRepository(context.Background(), filesDB)
	if err != nil {
		t.Fatal(err)
	}
	var renderer exporting.Renderer
	if realEngine {
		python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
		if python == "" {
			t.Skip("set isolated engine Python to run actual ffmpeg publication")
		}
		script, err := filepath.Abs("../../engines/video/export_engine.py")
		if err != nil {
			t.Fatal(err)
		}
		renderer = exporting.NewEngine(exporting.Config{Python: python, Script: script, Staging: rendering, ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")}, s.originals)
	}
	counted := &countedVideoRenderer{renderer: renderer}
	publisher := exporting.Publisher{Stager: exporting.CoreOriginalStager{Store: s.originals.(*assets.Store)}, Repository: repo}
	controller := exporting.NewController(s, counted, publisher, journal)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := controller.PauseAndDrain(ctx); err != nil {
			t.Error(err)
		}
	})
	return s, controller, journal, counted, p.ID, input
}
func waitVideoExportIdle(t *testing.T, c *exporting.Controller) {
	t.Helper()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for c.Active() > 0 {
		select {
		case <-deadline.C:
			t.Fatal("native export did not finish")
		case <-poll.C:
		}
	}
}
func TestActualVideoControllerPublishesMP4AndSurvivesRequestDisconnect(t *testing.T) {
	s, c, journal, renderer, project, input := controllerFixture(t, true)
	fresh := func(context.Context) error { return nil }
	request, cancel := context.WithCancel(context.Background())
	task, err := c.CreateExport(request, "owner", project, input, fresh)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "completed" || result.OutputAssetID == nil {
		t.Fatal(result, err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("render issued multiple times", renderer.calls.Load())
	}
	var metadataProject, metadataSHA, metadataState string
	if err = s.db.QueryRow(`SELECT project_id,fingerprint,processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, *result.OutputAssetID).Scan(&metadataProject, &metadataSHA, &metadataState); err != nil || metadataProject != project || metadataState != "ready" {
		t.Fatal(metadataProject, metadataState, err)
	}

	original, record, err := s.originals.Content(context.Background(), "owner", *result.OutputAssetID)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	sum := sha256.New()
	count, err := io.Copy(sum, original)
	if err != nil || count != record.ByteSize || record.MIMEType != "video/mp4" || !record.VideoProjectID.Valid || record.VideoProjectID.String != project {
		t.Fatal(record, err)
	}
	var detail struct {
		Output exporting.Output `json:"nativeOutput"`
	}
	if err = json.Unmarshal(result.Detail, &detail); err != nil || detail.Output.SHA256 != hex.EncodeToString(sum.Sum(nil)) || detail.Output.ByteSize != count || metadataSHA != detail.Output.SHA256 {
		t.Fatal(detail, err)
	}
	again, err := c.CreateExport(context.Background(), "owner", project, input, fresh)
	if err != nil || again.ID != task.ID {
		t.Fatal(again, err)
	}
	waitVideoExportIdle(t, c)
	if err = c.RecoverObserved(context.Background()); err != nil {
		t.Fatal(err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("request/recovery replay rendered again")
	}
	if err = journal.Walk(context.Background(), func(_ string, raw []byte) error {
		if strings.Contains(string(raw), "/Users/") {
			t.Fatal("private receipt contains machine path")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestActualVideoControllerRecoversConfirmedPublicationWithoutReplaying(t *testing.T) {
	s, c, journal, renderer, project, input := controllerFixture(t, true)
	lost := &lostVideoPublication{PublicationRepository: c.Publisher.Repository}
	c.Publisher.Repository = lost
	task, err := c.CreateExport(context.Background(), "owner", project, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "running" || result.OutputAssetID != nil {
		t.Fatal("unknown publication fabricated terminal", result, err)
	}
	restarted := exporting.NewController(s, renderer, c.Publisher, journal)
	if err = restarted.RecoverObserved(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err = s.ExportTask(context.Background(), "owner", project, task.ID)
	if err != nil || result.Status != "completed" || result.OutputAssetID == nil {
		t.Fatal(result, err)
	}
	if renderer.calls.Load() != 1 || lost.calls.Load() != 1 {
		t.Fatal("recovery repeated external work", renderer.calls.Load(), lost.calls.Load())
	}
}

type blockedVideoRenderer struct {
	started chan struct{}
	calls   atomic.Int32
}

func (r *blockedVideoRenderer) Render(ctx context.Context, _, _ string, _ exporting.Request, file *os.File) (exporting.Output, error) {
	r.calls.Add(1)
	body := []byte("private observed partial bytes")
	if _, err := file.Write(body); err != nil {
		return exporting.Output{}, err
	}
	if err := file.Sync(); err != nil {
		return exporting.Output{}, err
	}
	close(r.started)
	<-ctx.Done()
	sum := sha256.Sum256(body)
	return exporting.Output{SHA256: hex.EncodeToString(sum[:]), ByteSize: int64(len(body)), Partial: true}, ctx.Err()
}
func TestVideoControllerExplicitCancelAndStopRetainPartialAndNeverCancelOnRead(t *testing.T) {
	for _, mode := range []string{"cancel", "stop"} {
		t.Run(mode, func(t *testing.T) {
			s, c, journal, counted, project, input := controllerFixture(t, false)
			blocked := &blockedVideoRenderer{started: make(chan struct{})}
			counted.renderer = blocked
			if _, err := s.ExportPreview(context.Background(), "owner", project, input.PreviewInput); err != nil {
				t.Fatal(err)
			}
			if blocked.calls.Load() != 0 {
				t.Fatal("preflight launched engine")
			}
			task, err := c.CreateExport(context.Background(), "owner", project, input, func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-blocked.started:
			case <-time.After(5 * time.Second):
				t.Fatal("renderer not started")
			}
			if mode == "cancel" {
				if _, err = c.CancelExport(context.Background(), "owner", project, task.ID, func(context.Context) error { return nil }); err != nil {
					t.Fatal(err)
				}
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err = c.PauseAndDrain(ctx); err != nil {
					t.Fatal(err)
				}
			}
			waitVideoExportIdle(t, c)
			result, err := s.ExportTask(context.Background(), "owner", project, task.ID)
			if err != nil || result.Status != "cancelled" || result.OutputAssetID != nil {
				t.Fatal(result, err)
			}
			if err = journal.Walk(context.Background(), func(_ string, raw []byte) error {
				var proof struct {
					Observation exporting.Observation `json:"observation"`
				}
				if err := json.Unmarshal(raw, &proof); err != nil {
					return err
				}
				if !proof.Observation.Output.Partial || proof.Observation.Output.ByteSize != 30 {
					t.Fatal(proof.Observation)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "stop" {
				input.RequestID = "after-stop"
				if _, err = c.CreateExport(context.Background(), "owner", project, input, func(context.Context) error { return nil }); err == nil {
					t.Fatal("paused controller admitted work")
				}
				c.Resume()
			}
		})
	}
}

type videoSettlementOutage struct {
	exporting.PublicationRepository
	video *sql.DB
}

func (r *videoSettlementOutage) Publish(ctx context.Context, scope exporting.StageRequest, record assets.Asset) (exporting.PublishedFile, bool, error) {
	result, created, err := r.PublicationRepository.Publish(ctx, scope, record)
	if err != nil {
		return result, created, err
	}
	if err = r.video.Close(); err != nil {
		return result, created, err
	}
	return result, created, nil
}
func TestActualVideoControllerReopensObservedCompletionAfterSQLiteOutage(t *testing.T) {
	s, c, journal, renderer, projectID, input := controllerFixture(t, true)
	var sequence int
	var name, path string
	if err := s.db.QueryRow(`PRAGMA database_list`).Scan(&sequence, &name, &path); err != nil {
		t.Fatal(err)
	}
	c.Publisher.Repository = &videoSettlementOutage{PublicationRepository: c.Publisher.Repository, video: s.db}
	task, err := c.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	// The real movie and asset receipt committed. Its terminal private observation
	// survives in a checked private file even though SQL acknowledgement failed.
	if err = journal.Walk(context.Background(), func(_ string, raw []byte) error {
		var wrapper struct{ Observation exporting.Observation }
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			return err
		}
		if wrapper.Observation.Phase != "completed" || wrapper.Observation.Published == nil {
			t.Fatal(wrapper)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(path))
	reopened, err := schema.Open(context.Background(), root, "video")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	files := s.originals.(*assets.Store)
	policy := project.ReferencePolicy{Exports: s.scopes}
	references, err := retention.NewWithPolicy(reopened, files, "video_reference_mutations", "video", policy)
	if err != nil {
		t.Fatal(err)
	}
	restartedStore := NewVideoExportStore(NewProjects(reopened, references, files), s.scopes, files)
	restarted := exporting.NewController(restartedStore, renderer, c.Publisher, journal)
	if err = restarted.RecoverObserved(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err := restartedStore.ExportTask(context.Background(), "owner", projectID, task.ID)
	if err != nil || result.Status != "completed" || result.OutputAssetID == nil {
		t.Fatal(result, err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("SQLite recovery rerendered known movie")
	}
	outputPath := filepath.Join(root, "rendering", ".go-video-export-v1", task.ID+".mp4")
	if _, err = os.Lstat(outputPath); !os.IsNotExist(err) {
		t.Fatal("confirmed private duplicate not cleaned", err)
	}
}

type revokeAfterVideoRender struct {
	inner   exporting.Renderer
	revoked *atomic.Bool
}

func (r revokeAfterVideoRender) Render(ctx context.Context, owner, project string, request exporting.Request, file *os.File) (exporting.Output, error) {
	out, err := r.inner.Render(ctx, owner, project, request, file)
	r.revoked.Store(true)
	return out, err
}
func TestActualVideoControllerLateRevocationPreservesMovieWithoutPublishing(t *testing.T) {
	s, c, journal, renderer, projectID, input := controllerFixture(t, true)
	var revoked atomic.Bool
	renderer.renderer = revokeAfterVideoRender{renderer.renderer, &revoked}
	task, err := c.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error {
		if revoked.Load() {
			return errors.New("synthetic late revocation")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", projectID, task.ID)
	if err != nil || result.Status != "failed" || result.OutputAssetID != nil {
		t.Fatal(result, err)
	}
	if err = journal.Walk(context.Background(), func(_ string, raw []byte) error {
		var wrapper struct{ Observation exporting.Observation }
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			return err
		}
		if wrapper.Observation.Output.ByteSize <= 0 || wrapper.Observation.Output.Partial || wrapper.Observation.Published != nil {
			t.Fatal(wrapper)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("late revocation retried renderer")
	}
}
func TestVideoControllerUnknownClaimNeverReplaysOldQueuedTask(t *testing.T) {
	s, c, journal, renderer, projectID, input := controllerFixture(t, false)
	blocked := &blockedVideoRenderer{started: make(chan struct{})}
	renderer.renderer = blocked
	if _, err := s.db.Exec(`CREATE TRIGGER ignored_issue BEFORE UPDATE ON video_editor_tasks WHEN NEW.status='running' BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	task, err := c.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", projectID, task.ID)
	if err != nil || result.Status != "queued" {
		t.Fatal(result, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER ignored_issue`); err != nil {
		t.Fatal(err)
	}
	restarted := exporting.NewController(s, renderer, c.Publisher, journal)
	if err = restarted.RecoverObserved(context.Background()); err == nil {
		t.Fatal("unknown claim reported confirmed")
	}
	if _, err = restarted.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, restarted)
	if blocked.calls.Load() != 0 {
		t.Fatal("queued receipt issued engine after restart")
	}
}

func TestVideoControllerMissingEngineRejectsBeforeAdmission(t *testing.T) {
	s, c, _, _, projectID, input := controllerFixture(t, false)
	c.Engine = exporting.NewEngine(exporting.Config{}, s.originals)
	if _, err := c.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error { return nil }); err == nil {
		t.Fatal("unconfigured engine admitted a task")
	}
	items, err := s.ExportTasks(context.Background(), "owner", projectID)
	if err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
}

func TestVideoControllerQueuesOwnedWorkAndCancelsQueuedWithoutEngine(t *testing.T) {
	s, c, _, counted, projectID, input := controllerFixture(t, false)
	blocked := &blockedVideoRenderer{started: make(chan struct{})}
	counted.renderer = blocked
	fresh := func(context.Context) error { return nil }
	first, err := c.CreateExport(context.Background(), "owner", projectID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first renderer not started")
	}
	input.RequestID = "second-owned-export"
	second, err := c.CreateExport(context.Background(), "owner", projectID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := s.ExportTask(context.Background(), "owner", projectID, second.ID)
	if err != nil || queued.Status != "queued" {
		t.Fatal(queued, err)
	}
	if _, err = c.CancelExport(context.Background(), "owner", projectID, second.ID, fresh); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		result, err := s.ExportTask(context.Background(), "owner", projectID, second.ID)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == "cancelled" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("queued cancellation not delivered")
		case <-poll.C:
		}
	}
	if blocked.calls.Load() != 1 {
		t.Fatal("queued task invoked a busy second engine")
	}
	if _, err = c.CancelExport(context.Background(), "owner", projectID, first.ID, fresh); err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
}
func TestActualVideoControllerMetadataIgnorePreservesConfirmedMovieForRecovery(t *testing.T) {
	s, c, _, renderer, projectID, input := controllerFixture(t, true)
	if _, err := s.db.Exec(`CREATE TRIGGER ignore_output_metadata BEFORE INSERT ON video_editor_asset_metadata BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	task, err := c.CreateExport(context.Background(), "owner", projectID, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	result, err := s.ExportTask(context.Background(), "owner", projectID, task.ID)
	if err != nil || result.Status != "running" || result.OutputAssetID != nil {
		t.Fatal("half metadata/task commit", result, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER ignore_output_metadata`); err != nil {
		t.Fatal(err)
	}
	if err = c.RecoverObserved(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err = s.ExportTask(context.Background(), "owner", projectID, task.ID)
	if err != nil || result.Status != "completed" || result.OutputAssetID == nil {
		t.Fatal(result, err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("metadata recovery rerendered confirmed output")
	}
}
