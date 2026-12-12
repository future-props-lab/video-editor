package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/video-editor/internal/exporting"
)

func TestVideoOwnedAttemptHashesSecretAndRejectsForgedObservations(t *testing.T) {
	s := videoExportFixture(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, h, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = s.db.QueryRow(`SELECT nonce_sha256 FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&stored); err != nil || stored == h.nonce || len(stored) != 64 {
		t.Fatal(stored, err)
	}
	if strings.Contains(string(task.Detail), h.nonce) {
		t.Fatal("private nonce leaked into public task")
	}
	if _, err = h.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Receipt(exporting.Observation{Phase: "unknown", Problem: "本次执行未确认"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveExport(ctx, raw); err != nil {
		t.Fatal(err)
	}
	var privateObservation string
	if err = s.db.QueryRow(`SELECT observation FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&privateObservation); err != nil || strings.Contains(privateObservation, h.nonce) {
		t.Fatal("raw nonce persisted in SQL", err)
	}
	read, err := s.ExportTask(ctx, "owner", p.ID, task.ID)
	if err != nil || read.Status != "running" {
		t.Fatal(read, err)
	}
	if _, err = s.SettleObservedExport(ctx, raw, nil); err == nil {
		t.Fatal("unknown outcome invented terminal status")
	}
	var evidence exportEvidence
	if err = json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"nonce", "owner", "project", "frozen"} {
		altered := evidence
		switch mode {
		case "nonce":
			altered.Nonce = strings.Repeat("a", 64)
		case "owner":
			altered.Binding.Owner = "other"
		case "project":
			altered.Binding.Project = "other"
		case "frozen":
			altered.Binding.Frozen = strings.Repeat("b", 64)
		}
		body, _ := json.Marshal(altered)
		if err = s.ObserveExport(ctx, body); err == nil {
			t.Fatal("forged evidence accepted", mode)
		}
	}
	if _, again, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh); err != nil || again != nil {
		t.Fatal("recovery created live execution", err)
	}
}
func TestVideoObservedCancellationSettlesOriginalTaskDispatchAndPinsAtomically(t *testing.T) {
	testCancelledDispatch(t, false)
}

func TestVideoSettlementReplayDeliversOnlyThePendingRelease(t *testing.T) {
	testCancelledDispatch(t, true)
}

func testCancelledDispatch(t *testing.T, loseRelease bool) {
	t.Helper()
	s, assetsDB, _ := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, h, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RequestExportCancel(ctx, "owner", p.ID, task.ID, fresh); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Receipt(exporting.Observation{Phase: "cancelled", Problem: "用户取消导出"})
	if err != nil {
		t.Fatal(err)
	}
	if loseRelease {
		// The task has settled, but the Assets transaction cannot acknowledge
		// the release. Replaying the same observation must finish that step.
		if _, err := assetsDB.Exec(`CREATE TRIGGER skip_release BEFORE UPDATE OF resource_revision ON asset_reference_sets
            WHEN OLD.resource_kind='export' AND NEW.deleted=1 BEGIN SELECT RAISE(IGNORE); END`); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := s.SettleObservedExport(ctx, raw, nil); err == nil {
				t.Error("reported settlement while release was still pending")
			}
		}
		if _, err := assetsDB.Exec("DROP TRIGGER skip_release"); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.SettleObservedExport(ctx, raw, nil)
	if err != nil || result.Status != "cancelled" || result.OutputAssetID != nil {
		t.Fatal(result, err)
	}
	var settled bool
	var phase string
	if err = s.db.QueryRow(`SELECT settled FROM video_render_dispatches WHERE task_id=?`, task.ID).Scan(&settled); err != nil || !settled {
		t.Fatal(settled, err)
	}
	if err = s.db.QueryRow(`SELECT phase FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&phase); err != nil || phase != "settled" {
		t.Fatal(phase, err)
	}
	var revision int
	var deleted bool
	if err = assetsDB.QueryRow(`SELECT resource_revision,deleted FROM asset_reference_sets WHERE service_id='video' AND resource_kind='export' AND resource_id=?`, task.ID).Scan(&revision, &deleted); err != nil || revision != 1 || !deleted {
		t.Fatal(revision, deleted, err)
	}
	again, err := s.SettleObservedExport(ctx, raw, nil)
	if err != nil || again.Revision != result.Revision {
		t.Fatal("settlement replay changed task", again, err)
	}
}
func TestVideoObservedCompletionNeedsRealOwnedPublicationReceipt(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, h, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	out := exporting.Output{SHA256: strings.Repeat("a", 64), ByteSize: 24, Probe: json.RawMessage(`{"verified":true}`)}
	scope, err := exportStage(h, exporting.Observation{Output: out})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewVideoPublicationRepository(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	record := publicationRecord(p.ID, "result")
	record.OriginalFilename = scope.Filename
	published := exporting.Published(record)
	raw, err := h.Receipt(exporting.Observation{Phase: "completed", Output: out, Published: &published})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SettleObservedExport(ctx, raw, repo); err == nil {
		t.Fatal("unpublished private observation became completed")
	}
	if _, _, err = repo.Publish(ctx, scope, record); err != nil {
		t.Fatal(err)
	}
	result, err := s.SettleObservedExport(ctx, raw, repo)
	if err != nil || result.Status != "completed" || result.OutputAssetID == nil || *result.OutputAssetID != "result" {
		t.Fatal(result, err)
	}
	if _, err = s.ExportTask(ctx, "other", p.ID, task.ID); err == nil {
		t.Fatal("foreign account read completed export")
	}
}
func TestVideoTerminalSQLIgnoreKeepsObservedResultAndWholeTask(t *testing.T) {
	s := videoExportFixture(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	task, h, err := s.AdmitExport(ctx, "owner", p.ID, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	raw, _ := h.Receipt(exporting.Observation{Phase: "failed", Problem: "已确认本地导出失败"})
	if _, err = s.db.Exec(`CREATE TRIGGER ignore_settle BEFORE UPDATE ON video_render_dispatches BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SettleObservedExport(ctx, raw, nil); err == nil {
		t.Fatal("ignored terminal write acknowledged")
	}
	read, err := s.ExportTask(ctx, "owner", p.ID, task.ID)
	if err != nil || read.Status != "running" {
		t.Fatal(read, err)
	}
	var phase, observed string
	if err = s.db.QueryRow(`SELECT phase,observation FROM video_go_export_attempts_v1 WHERE task_id=?`, task.ID).Scan(&phase, &observed); err != nil || phase != "failed" || !strings.Contains(observed, exportHash(raw)) || strings.Contains(observed, h.nonce) {
		t.Fatal(phase, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER ignore_settle`); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.SettleObservedExport(ctx, raw, nil)
	if err != nil || recovered.Status != "failed" {
		t.Fatal(recovered, err)
	}
}
