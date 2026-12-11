package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"strings"
	"testing"
	"time"
)

func TestVideoPublicationUsesOriginalDescriptionNotBareContentDigest(t *testing.T) {
	s, db, _ := videoExportFixtureWithAssets(t)
	p, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	r, err := NewVideoPublicationRepository(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	scope := exporting.StageRequest{Owner: "owner", Project: p.ID, RequestID: strings.Repeat("a", 32), Filename: "原始电影.mp4", MIME: "video/mp4", SHA256: strings.Repeat("b", 64), ByteSize: 24}
	record := publicationRecord(p.ID, "published")
	record.OriginalFilename = scope.Filename
	if _, _, err = r.Publish(ctx, scope, record); err != nil {
		t.Fatal(err)
	}
	want, err := (contracts.OriginalDescription{Filename: scope.Filename, MIMEType: scope.MIME, ByteSize: scope.ByteSize, ContentSHA256: scope.SHA256}).Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	var actual string
	if err = db.QueryRow(`SELECT fingerprint FROM asset_video_file_write_receipts`).Scan(&actual); err != nil || actual != want || actual == scope.SHA256 {
		t.Fatal("wrong source receipt fingerprint", actual, err)
	}
	if prior, err := r.Prior(ctx, scope); err != nil || prior == nil || prior.ID != record.ID {
		t.Fatal("source descriptor receipt rejected", prior, err)
	}
	if _, err = db.Exec(`UPDATE asset_video_file_write_receipts SET fingerprint=?`, scope.SHA256); err != nil {
		t.Fatal(err)
	}
	var problem *fault.Error
	if _, err = r.Prior(ctx, scope); !errors.As(err, &problem) || problem.Code != "legacy_video_fingerprint_review" {
		t.Fatal("bare digest adopted without private proof", err)
	}
	if _, err = r.RecoverLegacyPublication(ctx, scope, nil); err == nil {
		t.Fatal("missing proof accepted")
	}
	denied := errors.New("synthetic private proof denied")
	if _, err = r.RecoverLegacyPublication(ctx, scope, func(context.Context, exporting.PublishedFile) error { return denied }); !errors.Is(err, denied) {
		t.Fatal("failed proof ignored", err)
	}
	if err = db.QueryRow(`SELECT fingerprint FROM asset_video_file_write_receipts`).Scan(&actual); err != nil || actual != scope.SHA256 {
		t.Fatal("review rewrote old evidence", err)
	}
}

func TestEarlierGoRawReceiptRecoversOnlyFromPrivateJournalAndActualMovie(t *testing.T) {
	s, c, journal, renderer, project, input := controllerFixture(t, true)
	ctx := context.Background()
	task, err := c.CreateExport(ctx, "owner", project, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(15 * time.Second)
	for c.Active() != 0 {
		select {
		case <-deadline:
			t.Fatal("renderer did not finish")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" {
		t.Fatal(task, err)
	}
	var proof []byte
	if err = journal.Walk(ctx, func(id string, raw []byte) error {
		if id == task.ID {
			proof = append([]byte(nil), raw...)
		}
		return nil
	}); err != nil || len(proof) == 0 {
		t.Fatal("private journal missing", err)
	}
	h, evidence, err := s.readEvidence(ctx, proof)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := exportStage(h, evidence.Observation)
	if err != nil {
		t.Fatal(err)
	}
	repo, ok := c.Publisher.Repository.(*VideoPublicationRepository)
	if !ok {
		t.Fatal("actual repository required")
	}
	if _, err = repo.db.Exec(`UPDATE asset_video_file_write_receipts SET fingerprint=? WHERE owner_user_id=? AND request_id=?`, scope.SHA256, scope.Owner, scope.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Prior(ctx, scope); err == nil {
		t.Fatal("raw fingerprint silently accepted")
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal("verified old Go receipt failed read-only recovery", err)
	}
	if renderer.calls.Load() != 1 {
		t.Fatal("legacy compatibility rerendered", renderer.calls.Load())
	}
	var fp string
	if err = repo.db.QueryRow(`SELECT fingerprint FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, scope.Owner, scope.RequestID).Scan(&fp); err != nil || fp != scope.SHA256 {
		t.Fatal("legacy receipt rewritten", err)
	}
	var changed exportEvidence
	if err = json.Unmarshal(proof, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Nonce = strings.Repeat("0", 64)
	bad, _ := json.Marshal(changed)
	if _, err = s.ReconcileExportObservation(ctx, bad, repo); err == nil {
		t.Fatal("forged private proof accepted")
	}
}
