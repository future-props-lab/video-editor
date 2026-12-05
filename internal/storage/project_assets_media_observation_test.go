package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func realOwnedMediaResult(t *testing.T) (*ProjectAssetIntakes, *OwnedProjectMedia, projectassets.MediaObservation, *projectassets.MediaArtifacts) {
	t.Helper()
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("set isolated Python and local ffmpeg for actual owned media delivery")
	}
	s, h, observation, publication, originals := publishedNativeIntake(t)
	ctx := context.Background()
	registration, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	handles, err := registration.Register(ctx, publication, originals, func(context.Context) error { return nil })
	if err != nil || len(handles) != 1 {
		t.Fatal(handles, err)
	}
	handle := handles[0]
	plan, err := handle.Issue(ctx, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	source, err := projectassets.ReadVerifiedOriginal(ctx, originals, plan.Owner, plan.Project, observation.Originals[0])
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"engine", "artifacts"} {
		if err = os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	destinations := map[string]*os.File{}
	for _, name := range []string{"proxy", "thumbnail", "waveform"} {
		file, err := os.CreateTemp(root, name+"-*")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		destinations[name] = file
	}
	script, err := filepath.Abs("../../engines/video/media_engine.py")
	if err != nil {
		t.Fatal(err)
	}
	engine := projectassets.NewMediaEngine(projectassets.MediaConfig{Python: python, Script: script, Staging: filepath.Join(root, "engine"), ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")})
	result, err := engine.Process(ctx, plan.Descriptor, source, destinations)
	if err != nil {
		t.Fatal(result, err)
	}
	artifacts, err := projectassets.OpenMediaArtifacts(root, "artifacts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { artifacts.Close() })
	receipt, err := artifacts.Preserve(ctx, plan, result, destinations)
	if err != nil {
		t.Fatal(err)
	}
	return s, handle, projectassets.MediaObservation{Status: "completed", Result: result, Artifact: receipt}, artifacts
}
func TestActualProjectMediaDeliveryRetainsFilesAndCommitsOriginalTaskAtomically(t *testing.T) {
	s, h, observation, files := realOwnedMediaResult(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`UPDATE video_editor_asset_metadata SET default_effects='{"gain":0.5}',revision=revision+1 WHERE asset_id=?`, h.plan.Descriptor.AssetID); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Receipt(observation)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	// Suppressed task acknowledgement rolls back the prior ready metadata write.
	if _, err = s.db.Exec(`CREATE TRIGGER ignored_media_task BEFORE UPDATE ON video_editor_tasks BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err == nil {
		t.Fatal("silent task update confirmed media")
	}
	var state string
	if err = s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata`).Scan(&state); err != nil || state != "processing" {
		t.Fatal(state, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER ignored_media_task`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var status, processing, effects, fingerprint, stored string
	var progress int
	if err = s.db.QueryRow(`SELECT t.status,t.progress,m.processing_status,m.default_effects,m.fingerprint,n.observation FROM video_editor_tasks t JOIN video_media_dispatches d ON d.task_id=t.id JOIN video_editor_asset_metadata m ON m.asset_id=d.asset_id JOIN video_go_media_attempts_v1 n ON n.task_id=t.id WHERE t.id=?`, h.plan.ID).Scan(&status, &progress, &processing, &effects, &fingerprint, &stored); err != nil || status != "completed" || progress != 100 || processing != "ready" || effects != "{\"gain\":0.5}" || fingerprint != h.plan.Descriptor.SHA256 || strings.Contains(stored, h.nonce) {
		t.Fatal(status, progress, processing, effects, fingerprint, err)
	}
	file, err := files.Open(ctx, h.plan, observation.Result, *observation.Artifact, "thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if body, err := io.ReadAll(file); err != nil || len(body) == 0 {
		t.Fatal(len(body), err)
	}
	// Recovery of the original registration cannot cancel this completed task.
	// Reconstructing this result evidence does not grant another Issue handle.
	restored, _, err := s.readMediaEvidence(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restored.Issue(ctx, func(context.Context) error { return nil }); err == nil {
		t.Fatal("settled proof reissued media")
	}
}
func TestProjectMediaUnknownEvidenceCannotBecomeFailureAndLaterConfirmedResultCanSettle(t *testing.T) {
	s, h, completed, files := realOwnedMediaResult(t)
	ctx := context.Background()
	unknown := completed
	unknown.Status = "unknown"
	unknown.Result.ExecutionUnconfirmed = true
	unknown.Problem = "owned cleanup not confirmed"
	raw, err := h.Receipt(unknown)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err = s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err == nil {
		t.Fatal("unknown media became terminal")
	}
	var status string
	if err = s.db.QueryRow(`SELECT status FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&status); err != nil || status != "running" {
		t.Fatal(status, err)
	}
	// A later confirmed observation must reference a matching immutable manifest;
	// the original completed manifest was retained, never re-rendered.
	raw, err = h.Receipt(completed)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err = s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveMedia(ctx, mustMediaReceipt(t, h, unknown)); err == nil {
		t.Fatal("older unknown overwrote confirmed result")
	}
}
func mustMediaReceipt(t *testing.T, h *OwnedProjectMedia, o projectassets.MediaObservation) []byte {
	t.Helper()
	raw, err := h.Receipt(o)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestProjectMediaCancelledCausePreservesUncertainty(t *testing.T) {
	if !projectassets.MediaUnconfirmed(projectassets.PreserveMediaUncertainty(context.Canceled)) {
		t.Fatal("cancelled cause lost uncertainty")
	}
	if !errors.Is(projectassets.PreserveMediaUncertainty(context.Canceled), context.Canceled) {
		t.Fatal("cause lost")
	}
}

func TestActualProjectMediaCancellationKeepsObservedDerivativeAndOriginalMetadata(t *testing.T) {
	s, h, completed, files := realOwnedMediaResult(t)
	ctx := context.Background()
	retained, err := files.Open(ctx, h.plan, completed.Result, *completed.Artifact, "thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	cancelled := completed
	cancelled.Status = "cancelled"
	cancelled.Problem = "剪辑素材处理已取消"
	cancelled.Result.Variants = map[string]projectassets.DerivedFile{}
	partial := completed.Result.Variants["thumbnail"]
	partial.Partial = true
	cancelled.Result.Variants["thumbnail"] = partial
	cancelled.Artifact, err = files.Preserve(ctx, h.plan, cancelled.Result, map[string]*os.File{"thumbnail": retained})
	if err != nil {
		t.Fatal(err)
	}
	raw := mustMediaReceipt(t, h, cancelled)
	if err = s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err = s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var task, status, fingerprint string
	var thumbnail *string
	if err = s.db.QueryRow(`SELECT t.status,m.processing_status,m.fingerprint,m.thumbnail_filename FROM video_editor_tasks t JOIN video_media_dispatches d ON d.task_id=t.id JOIN video_editor_asset_metadata m ON m.asset_id=d.asset_id WHERE t.id=?`, h.plan.ID).Scan(&task, &status, &fingerprint, &thumbnail); err != nil || task != "cancelled" || status != "failed" || fingerprint != "" || thumbnail != nil {
		t.Fatal(task, status, fingerprint, thumbnail, err)
	}
	if err = files.Verify(ctx, h.plan, cancelled); err != nil {
		t.Fatal("cancellation lost observed partial", err)
	}
}
func TestActualProjectMediaUnknownCommitRetainsObservedResultForIdempotentDelivery(t *testing.T) {
	s, h, observation, files := realOwnedMediaResult(t)
	ctx := context.Background()
	raw := mustMediaReceipt(t, h, observation)
	if err := s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TABLE media_synthetic_parent(id TEXT PRIMARY KEY);CREATE TABLE media_synthetic_child(id TEXT REFERENCES media_synthetic_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER media_unknown_settlement AFTER UPDATE ON video_go_media_attempts_v1 WHEN NEW.phase='completed' BEGIN INSERT INTO media_synthetic_child(id) VALUES('missing'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); !projectassets.MediaUnconfirmed(err) {
		t.Fatal("unknown source commit lost uncertainty", err)
	}
	if err := files.Verify(ctx, h.plan, observation); err != nil {
		t.Fatal("unknown commit lost confirmed files", err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER media_unknown_settlement`); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err != nil {
		t.Fatal("known result could not be delivered without rendering", err)
	}
	var status string
	if err := s.db.QueryRow(`SELECT status FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&status); err != nil || status != "completed" {
		t.Fatal(status, err)
	}
}

func TestActualPrivateMediaFirstPublicationNeedsFreshButConfirmedAckDoesNot(t *testing.T) {
	s, h, observation, files := realOwnedMediaResult(t)
	ctx := context.Background()
	raw := mustMediaReceipt(t, h, observation)
	if err := s.ObserveMedia(ctx, raw); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("revoked after complete byte custody check")
	calls := 0
	if err := s.SettleMedia(ctx, raw, files, func(context.Context) error {
		calls++
		if calls == 2 {
			return denied
		}
		return nil
	}); !errors.Is(err, denied) || calls != 2 {
		t.Fatal(err, calls)
	}
	var state string
	if err := s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, h.plan.Descriptor.AssetID).Scan(&state); err != nil || state != "processing" {
		t.Fatal("revoked publication became visible", state, err)
	}
	if err := s.SettleMedia(ctx, raw, files, nil); err == nil {
		t.Fatal("recovery silently published a private observation")
	}
	if err := files.Verify(ctx, h.plan, observation); err != nil {
		t.Fatal("holding authorization lost private result", err)
	}
	if err := s.SettleMedia(ctx, raw, files, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleMedia(ctx, raw, files, nil); err != nil {
		t.Fatal("confirmed local acknowledgement required old browser authority", err)
	}
}
