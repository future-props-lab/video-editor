package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func retryFixture(t *testing.T) (*ProjectAssetIntakes, *OwnedProjectMedia, projectassets.OriginalFact) {
	t.Helper()
	s, h, _, _, _ := intakeControllerFixture(t)
	fact := projectassets.OriginalFact{Original: projectassets.Original{ID: h.plan.Descriptor.AssetID, OriginalFilename: h.plan.Descriptor.Filename, MIME: h.plan.Descriptor.MIME, Kind: h.plan.Descriptor.Kind, ByteSize: h.plan.Descriptor.ByteSize}, Description: descriptionForMediaPlan(h.plan)}
	return s, h, fact
}

func TestMediaRetryConcurrentAdmissionPreservesSourceMetadataAndOnlyOneLiveHandle(t *testing.T) {
	s, h, fact := retryFixture(t)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	if _, err := s.db.Exec(`UPDATE video_editor_asset_metadata SET default_effects='{"chromaKey":null}',probe='{"kept":true}' WHERE asset_id=?`, fact.Original.ID); err != nil {
		t.Fatal(err)
	}
	prepared := make([]projectassets.PreparedMediaRetry, 8)
	for i := range prepared {
		var err error
		prepared[i], err = s.PrepareMediaRetry(ctx, h.plan.Owner, h.plan.Project, fact, fresh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = json.Marshal(prepared[i]); err == nil {
			t.Fatal("serialized live claim")
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var winner projectassets.OwnedMedia
	pendingCount := 0
	for _, p := range prepared {
		wg.Go(func() {
			claim, pending, err := p.Commit(ctx, fresh)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
			if claim != nil {
				if winner != nil {
					t.Error("two live claims")
				}
				winner = claim
			}
			if pending != nil {
				pendingCount++
			}
		})
	}
	wg.Wait()
	if winner == nil || pendingCount != 7 {
		t.Fatal(winner, pendingCount)
	}
	var effects, probe, status string
	var revision int
	if err := s.db.QueryRow(`SELECT default_effects,probe,processing_status,revision FROM video_editor_asset_metadata WHERE asset_id=?`, fact.Original.ID).Scan(&effects, &probe, &status, &revision); err != nil || effects != "{\"chromaKey\":null}" || probe != "{\"kept\":true}" || status != "queued" {
		t.Fatal(effects, probe, status, revision, err)
	}
	plan, err := winner.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var intake sql.NullString
	var nonce string
	if err = s.db.QueryRow(`SELECT intake_id,nonce_sha256 FROM video_go_media_attempts_v1 WHERE task_id=?`, plan.ID).Scan(&intake, &nonce); err != nil || intake.Valid || len(nonce) != 64 {
		t.Fatal(intake, nonce, err)
	}
	if _, err = winner.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err = winner.Issue(ctx, fresh); err == nil {
		t.Fatal("issued twice")
	}
	for _, p := range prepared {
		if _, _, err = p.Commit(ctx, fresh); err == nil {
			t.Fatal("reused admission")
		}
	}
}

func TestMediaRetryKnownRollbackAndLateRevocationDoNotCreateTasks(t *testing.T) {
	for _, mode := range []string{"late-revocation", "sql-ignore"} {
		t.Run(mode, func(t *testing.T) {
			s, h, fact := retryFixture(t)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			p, err := s.PrepareMediaRetry(ctx, h.plan.Owner, h.plan.Project, fact, fresh)
			if err != nil {
				t.Fatal(err)
			}
			var before int
			s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&before)
			if mode == "sql-ignore" {
				if _, err = s.db.Exec(`CREATE TRIGGER retry_ignore BEFORE INSERT ON video_media_dispatches BEGIN SELECT RAISE(IGNORE); END`); err != nil {
					t.Fatal(err)
				}
			} else {
				fresh = func(context.Context) error { return errors.New("revoked") }
			}
			claim, _, err := p.Commit(ctx, fresh)
			if err == nil || claim != nil {
				t.Fatal(claim, err)
			}
			var after int
			s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&after)
			if before != after {
				t.Fatal(before, after)
			}
			if err = s.RecoverMediaRetry(ctx, p.Receipt()); err != nil {
				t.Fatal("known no commit recovery", err)
			}
		})
	}
}

func TestMediaRetryRecoveryNeverReclaimsOrReissuesNativeOrLegacyWork(t *testing.T) {
	for _, mode := range []string{"reserved", "issued", "unknown", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			s, h, fact := retryFixture(t)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			p, err := s.PrepareMediaRetry(ctx, h.plan.Owner, h.plan.Project, fact, fresh)
			if err != nil {
				t.Fatal(err)
			}
			claim, _, err := p.Commit(ctx, fresh)
			if err != nil {
				t.Fatal(err)
			}
			plan, _ := claim.Plan()
			switch mode {
			case "issued", "unknown":
				if _, err = claim.Issue(ctx, fresh); err != nil {
					t.Fatal(err)
				}
				if mode == "unknown" {
					if _, err = s.db.Exec(`UPDATE video_go_media_attempts_v1 SET phase='unknown' WHERE task_id=?`, plan.ID); err != nil {
						t.Fatal(err)
					}
				}
			case "legacy":
				if _, err = s.db.Exec(`DELETE FROM video_go_media_attempts_v1 WHERE task_id=?`, plan.ID); err != nil {
					t.Fatal(err)
				}
			}
			err = s.RecoverMediaRetry(ctx, p.Receipt())
			if mode == "legacy" {
				if err == nil {
					t.Fatal("adopted imported task")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			var state string
			if err = s.db.QueryRow(`SELECT status FROM video_editor_tasks WHERE id=?`, plan.ID).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if mode == "reserved" {
				if state != "cancelled" {
					t.Fatal(state)
				}
				if err = s.RecoverMediaRetry(ctx, p.Receipt()); err != nil {
					t.Fatal(err)
				}
			} else {
				pending, err := s.MediaPending(ctx, h.plan.Owner, h.plan.Project, fact.Original.ID)
				if err != nil || pending == nil || pending.TaskID != plan.ID {
					t.Fatal(pending, err)
				}
				again, err := s.PrepareMediaRetry(ctx, h.plan.Owner, h.plan.Project, fact, fresh)
				if err != nil {
					t.Fatal(err)
				}
				live, pending, err := again.Commit(ctx, fresh)
				if err != nil || live != nil || pending == nil {
					t.Fatal(live, pending, err)
				}
			}
			// A foreign or forged proof cannot close the task.
			var forged retryEvidence
			json.Unmarshal(p.Receipt(), &forged)
			forged.Nonce = strings.Repeat("a", 64)
			raw, _ := json.Marshal(forged)
			if mode != "legacy" && s.RecoverMediaRetry(ctx, raw) == nil {
				t.Fatal("accepted forged nonce")
			}
		})
	}
}

func TestActualMediaRetryReprocessesOriginalOnceAndKeepsOriginalSHA(t *testing.T) {
	s, h, _, media, fixture := intakeControllerFixture(t)
	ctx := context.Background()
	files := fixture.config.Originals.(*assets.Store)
	controller := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{Retries: s, Repository: ProjectIntakeControllerStore{Store: s, Publication: fixture.publication, Originals: files}, Publication: fixture.publication, Originals: files, Stager: projectassets.CoreOriginalPreparer{Store: files}, Journal: fixture.config.Journal, Media: media})
	originals, err := controller.Retry(ctx, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, func(context.Context) error { return nil })
	if err != nil || len(originals) != 1 || originals[0].ID != h.plan.Descriptor.AssetID {
		t.Fatal(originals, err)
	}
	var task string
	if err = s.db.QueryRow(`SELECT id FROM video_editor_tasks WHERE request_id LIKE 'media-retry-%'`).Scan(&task); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = media.Wait(wait, h.plan.Owner, h.plan.Project, task); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal(fixture.renderer.calls.Load())
	}
	var state string
	if err = s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=?`, originals[0].ID).Scan(&state); err != nil || state != "ready" {
		t.Fatal(state, err)
	}
	fact := projectassets.OriginalFact{Original: originals[0], Description: descriptionForMediaPlan(h.plan)}
	file, err := projectassets.ReadVerifiedOriginal(ctx, files, h.plan.Owner, h.plan.Project, fact)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err = controller.PauseAndDrain(ctx); err != nil {
		t.Fatal(err)
	}
	if err = controller.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if fixture.renderer.calls.Load() != 1 {
		t.Fatal("recovery rendered")
	}
}

func descriptionForMediaPlan(p projectassets.MediaPlan) contracts.OriginalDescription {
	return contracts.OriginalDescription{Filename: p.Descriptor.Filename, MIMEType: p.Descriptor.MIME, ByteSize: p.Descriptor.ByteSize, ContentSHA256: p.Descriptor.SHA256}
}
