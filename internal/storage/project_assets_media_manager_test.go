package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type countedMediaRenderer struct {
	actual     projectassets.MediaRenderer
	calls      atomic.Int32
	after      func()
	gate       chan struct{}
	started    chan struct{}
	unknown    bool
	unreported bool
}

func (c *countedMediaRenderer) Ready() error { return c.actual.Ready() }
func (c *countedMediaRenderer) Process(ctx context.Context, d projectassets.MediaDescriptor, input *os.File, outputs map[string]*os.File) (projectassets.MediaResult, error) {
	c.calls.Add(1)
	if c.unreported {
		_, err := outputs["thumbnail"].Write([]byte("unique unreported bytes"))
		if err != nil {
			return projectassets.MediaResult{}, err
		}
		return projectassets.MediaResult{Variants: map[string]projectassets.DerivedFile{}}, context.Canceled
	}
	if c.unknown {
		return projectassets.MediaResult{ExecutionUnconfirmed: true, Variants: map[string]projectassets.DerivedFile{}}, projectassets.PreserveMediaUncertainty(context.Canceled)
	}
	if c.started != nil {
		close(c.started)
	}
	if c.gate != nil {
		select {
		case <-c.gate:
		case <-ctx.Done():
			return projectassets.MediaResult{Variants: map[string]projectassets.DerivedFile{}}, ctx.Err()
		}
	}
	result, err := c.actual.Process(ctx, d, input, outputs)
	if c.after != nil {
		c.after()
	}
	return result, err
}
func mediaManagerFixture(t *testing.T) (*ProjectAssetIntakes, *OwnedProjectMedia, *projectassets.MediaManager, countedMediaConfig) {
	t.Helper()
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("set isolated Python and actual ffmpeg")
	}
	s, h, observation, publication, originals := publishedNativeIntake(t)
	registration, err := h.PrepareRegistration(context.Background(), observation)
	if err != nil {
		t.Fatal(err)
	}
	handles, err := registration.Register(context.Background(), publication, originals, func(context.Context) error { return nil })
	if err != nil || len(handles) != 1 {
		t.Fatal(handles, err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	for _, leaf := range []string{"engine", "artifacts", "journal", "temporary"} {
		if err = os.MkdirAll(filepath.Join(root, "media", leaf), 0700); err != nil {
			t.Fatal(err)
		}
	}
	artifacts, err := projectassets.OpenMediaArtifacts(root, "media/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { artifacts.Close() })
	journal, err := projectassets.OpenProjectAssetJournal(root, "media", "journal")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.Close() })
	script, err := filepath.Abs("../../engines/video/media_engine.py")
	if err != nil {
		t.Fatal(err)
	}
	renderer := &countedMediaRenderer{actual: projectassets.NewMediaEngine(projectassets.MediaConfig{Python: python, Script: script, Staging: filepath.Join(root, "media", "engine"), ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")})}
	config := projectassets.MediaManagerConfig{Renderer: renderer, Originals: originals, Delivery: ProjectMediaDelivery{Store: s, Files: artifacts}, Artifacts: artifacts, Journal: journal, TemporaryRoot: filepath.Join(root, "media", "temporary")}
	manager, err := projectassets.NewMediaManager(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	return s, handles[0], manager, countedMediaConfig{config, renderer, publication}
}

type countedMediaConfig struct {
	config      projectassets.MediaManagerConfig
	renderer    *countedMediaRenderer
	publication *ProjectAssetPublication
}

func waitOwnedMedia(t *testing.T, m *projectassets.MediaManager, h *OwnedProjectMedia) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return m.Wait(ctx, h.plan.Owner, h.plan.Project, h.plan.ID)
}
func TestActualOwnedMediaManagerCompletesAndRestartNeverCallsRenderer(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	if fixture.renderer.calls.Load() != 0 {
		t.Fatal("constructing manager invoked renderer")
	}
	if err := manager.Start(h, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("actual renderer count", fixture.renderer.calls.Load())
	}
	if err := manager.Start(h, func(context.Context) error { return nil }); err == nil {
		t.Fatal("same owned handle started twice")
	}
	if err := manager.Wait(context.Background(), "other", h.plan.Project, h.plan.ID); err == nil {
		t.Fatal("foreign owner read manager result")
	}
	var state string
	if err := s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, h.plan.Descriptor.AssetID).Scan(&state); err != nil || state != "ready" {
		t.Fatal(state, err)
	}
	restarted, err := projectassets.NewMediaManager(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = waitOwnedMedia(t, restarted, h); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("restart replayed media engine")
	}
	if err = restarted.PauseAndDrain(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestActualMediaManagerRevocationHoldsPrivateResultUntilExplicitAuthorization(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	var revoked atomic.Bool
	fixture.renderer.after = func() { revoked.Store(true) }
	denied := errors.New("browser session revoked")
	if err := manager.Start(h, func(context.Context) error {
		if revoked.Load() {
			return denied
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); !errors.Is(err, denied) {
		t.Fatal("private publication did not honor revocation", err)
	}
	var state string
	if err := s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, h.plan.Descriptor.AssetID).Scan(&state); err != nil || state != "processing" {
		t.Fatal(state, err)
	}
	restarted, err := projectassets.NewMediaManager(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = waitOwnedMedia(t, restarted, h); err == nil {
		t.Fatal("restart published private observed without fresh authority")
	}
	if err = restarted.PauseAndDrain(context.Background()); err == nil {
		t.Fatal("held private result did not block stop")
	}
	if err = restarted.ResumeDelivery(context.Background(), h.plan.Owner, h.plan.Project, h.plan.ID, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("explicit result authorization rerendered")
	}
	if err = restarted.PauseAndDrain(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestOwnedMediaManagerExplicitCancelAndEarlyRevokeSettleKnownFacts(t *testing.T) {
	for _, mode := range []string{"early-revoke", "cancel-active"} {
		t.Run(mode, func(t *testing.T) {
			s, h, manager, fixture := mediaManagerFixture(t)
			fresh := func(context.Context) error { return errors.New("revoked before issue") }
			if mode == "cancel-active" {
				fixture.renderer.gate = make(chan struct{})
				fixture.renderer.started = make(chan struct{})
				fresh = func(context.Context) error { return nil }
			}
			if err := manager.Start(h, fresh); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel-active" {
				select {
				case <-fixture.renderer.started:
				case <-time.After(5 * time.Second):
					t.Fatal("renderer did not start")
				}
				if err := manager.Cancel(h.plan.Owner, h.plan.Project, h.plan.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := waitOwnedMedia(t, manager, h); err != nil {
				t.Fatal(err)
			}
			var status, metadata string
			if err := s.db.QueryRow(`SELECT t.status,m.processing_status FROM video_editor_tasks t JOIN video_media_dispatches d ON d.task_id=t.id JOIN video_editor_asset_metadata m ON m.asset_id=d.asset_id WHERE t.id=?`, h.plan.ID).Scan(&status, &metadata); err != nil || metadata != "failed" {
				t.Fatal(status, metadata, err)
			}
			if mode == "early-revoke" && (status != "failed" || fixture.renderer.calls.Load() != 0) {
				t.Fatal(status, fixture.renderer.calls.Load())
			}
			if mode == "cancel-active" && status != "cancelled" {
				t.Fatal(status)
			}
			if err := manager.PauseAndDrain(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOwnedMediaManagerUnknownCancelledCauseBlocksStopAndNeverReplays(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	fixture.renderer.unknown = true
	if err := manager.Start(h, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); !projectassets.MediaUnconfirmed(err) {
		t.Fatal(err)
	}
	var status, phase string
	if err := s.db.QueryRow(`SELECT t.status,n.phase FROM video_editor_tasks t JOIN video_go_media_attempts_v1 n ON n.task_id=t.id WHERE t.id=?`, h.plan.ID).Scan(&status, &phase); err != nil || status != "running" || phase != "unknown" {
		t.Fatal(status, phase, err)
	}
	if err := manager.PauseAndDrain(context.Background()); err == nil {
		t.Fatal("unknown task allowed stop")
	}
	restarted, err := projectassets.NewMediaManager(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = waitOwnedMedia(t, restarted, h); err == nil {
		t.Fatal("restart resolved unknown without new facts")
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("unknown job replayed renderer")
	}
}

func TestActualMediaCustodyRetainsUniqueOutputWhenArtifactPublicationFails(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	ctx := context.Background()
	fixture.renderer.after = func() { _ = fixture.config.Artifacts.Close() }
	if err := manager.Start(h, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); !projectassets.MediaUnconfirmed(err) {
		t.Fatal("publication failure did not retain unknown", err)
	}
	record, err := fixture.config.Journal.Read(ctx, "custody-"+h.plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	var custody struct {
		Plan    projectassets.MediaPlan    `json:"plan"`
		Outputs map[string]string          `json:"outputs"`
		Result  *projectassets.MediaResult `json:"result"`
		Status  string                     `json:"status"`
	}
	if err = json.Unmarshal(record.Raw, &custody); err != nil || custody.Plan.ID != h.plan.ID || custody.Plan.Owner != h.plan.Owner || custody.Plan.Project != h.plan.Project || custody.Status != "completed" || custody.Result == nil {
		t.Fatal("custody lost task/owner/project/result", err)
	}
	file, err := os.Open(filepath.Join(fixture.config.TemporaryRoot, custody.Outputs["thumbnail"]))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	file.Close()
	if err != nil || hex.EncodeToString(hash.Sum(nil)) != custody.Result.Variants["thumbnail"].SHA256 {
		t.Fatal("unique thumbnail lost", err)
	}
	root := filepath.Dir(filepath.Dir(fixture.config.TemporaryRoot))
	artifacts, err := projectassets.OpenMediaArtifacts(root, "media/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer artifacts.Close()
	config := fixture.config
	config.Artifacts = artifacts
	config.Delivery = ProjectMediaDelivery{Store: s, Files: artifacts}
	restarted, err := projectassets.NewMediaManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if err = waitOwnedMedia(t, restarted, h); err == nil {
		t.Fatal("custody auto-published unknown")
	}
	if err = restarted.PauseAndDrain(ctx); err == nil {
		t.Fatal("custody allowed unknown stop")
	}
	if err = restarted.ResumeDelivery(ctx, h.plan.Owner, h.plan.Project, h.plan.ID, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("explicit custody delivery rerendered", fixture.renderer.calls.Load())
	}
	var status string
	if err = s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, h.plan.Descriptor.AssetID).Scan(&status); err != nil || status != "ready" {
		t.Fatal(status, err)
	}
	if err = restarted.PauseAndDrain(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMediaManagerUnreportedUniqueBytesNeverBecomeKnownCancellation(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	fixture.renderer.unreported = true
	if err := manager.Start(h, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); !projectassets.MediaUnconfirmed(err) {
		t.Fatal("unreported unique output became terminal", err)
	}
	var status string
	if err := s.db.QueryRow(`SELECT status FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&status); err != nil || status != "running" {
		t.Fatal(status, err)
	}
	record, err := fixture.config.Journal.Read(context.Background(), "custody-"+h.plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	var custody struct {
		Outputs map[string]string `json:"outputs"`
		Status  string            `json:"status"`
	}
	if err = json.Unmarshal(record.Raw, &custody); err != nil || custody.Status != "unknown" {
		t.Fatal(custody.Status, err)
	}
	raw, err := os.ReadFile(filepath.Join(fixture.config.TemporaryRoot, custody.Outputs["thumbnail"]))
	if err != nil || string(raw) != "unique unreported bytes" {
		t.Fatal("unique bytes were removed", err)
	}
}
