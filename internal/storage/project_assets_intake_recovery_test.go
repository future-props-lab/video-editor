package storage

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type publicationFailureBoundary struct {
	actual *ProjectAssetPublication
	after  bool
	revoke *atomic.Bool
	calls  atomic.Int32
}

func (p *publicationFailureBoundary) Prior(ctx context.Context, scope projectassets.PublicationScope) ([]projectassets.Original, error) {
	return p.actual.Prior(ctx, scope)
}
func (p *publicationFailureBoundary) Publish(ctx context.Context, scope projectassets.PublicationScope, candidates []projectassets.Candidate) ([]projectassets.Original, bool, error) {
	p.calls.Add(1)
	if !p.after {
		return nil, false, errors.New("publication acknowledgement unknown")
	}
	out, created, err := p.actual.Publish(ctx, scope, candidates)
	if err != nil {
		return nil, false, err
	}
	if p.revoke != nil {
		p.revoke.Store(true)
		return out, created, nil
	}
	return nil, false, errors.New("publication committed but acknowledgement lost")
}
func TestActualIntakeRecoveryDeliversOriginalReceiptWithoutRestagingOrExecuting(t *testing.T) {
	for _, mode := range []string{"lost-publication-ack", "revoked-before-registration", "unconfirmed-no-receipt"} {
		t.Run(mode, func(t *testing.T) {
			s, h, _, media, fixture := intakeControllerFixture(t)
			files := fixture.config.Originals.(*assets.Store)
			var revoked atomic.Bool
			publication := &publicationFailureBoundary{actual: fixture.publication, after: mode != "unconfirmed-no-receipt"}
			if mode == "revoked-before-registration" {
				publication.revoke = &revoked
			}
			controller := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{Repository: ProjectIntakeControllerStore{Store: s, Publication: fixture.publication, Originals: files}, Publication: publication, Originals: files, Stager: projectassets.CoreOriginalPreparer{Store: files}, Journal: fixture.config.Journal, Media: media})
			source, d, _ := sourceForNativeUpload(t, h, files)
			if _, err := controller.Upload(context.Background(), h.plan.Owner, h.plan.Project, d, source, func(context.Context) error {
				if revoked.Load() {
					return errors.New("session revoked")
				}
				return nil
			}); !projectassets.MediaUnconfirmed(err) {
				t.Fatal("unconfirmed intake lost classification", err)
			}
			for range 2 {
				err := controller.Recover(context.Background())
				if mode == "unconfirmed-no-receipt" {
					if !projectassets.MediaUnconfirmed(err) {
						t.Fatal("missing receipt replayed/rejected unknown", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
			var state string
			if err := s.db.QueryRow(`SELECT state FROM video_asset_intakes WHERE id<>?`, h.plan.IntakeID).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if mode == "unconfirmed-no-receipt" {
				if state != "pending" {
					t.Fatal(state)
				}
				if err := controller.PauseAndDrain(context.Background()); err == nil {
					t.Fatal("unknown publication allowed stop")
				}
			} else {
				if state != "settled" {
					t.Fatal(state)
				}
				if err := controller.PauseAndDrain(context.Background()); err != nil {
					t.Fatal(err)
				}
				var status string
				if err := s.db.QueryRow(`SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id<>?`, h.plan.Descriptor.AssetID).Scan(&status); err != nil || status != "failed" {
					t.Fatal("unissued media was not explicitly retained for retry", status, err)
				}
			}
			if publication.calls.Load() != 1 || fixture.renderer.calls.Load() != 0 {
				t.Fatal("recovery restaged or executed", publication.calls.Load(), fixture.renderer.calls.Load())
			}
		})
	}
}
func TestNativeIntakeReservedJournalCanRejectProvenUnsubmittedStaging(t *testing.T) {
	s, h, controller, _, fixture := intakeControllerFixture(t)
	ctx := context.Background()
	_, d, _ := sourceForNativeUpload(t, h, fixture.config.Originals)
	_, owned, err := s.Reserve(ctx, h.plan.Owner, h.plan.Project, projectassets.IntakeInput{Upload: &d}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	raw, err := owned.Receipt(projectassets.IntakeObservation{Phase: "reserved"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.config.Journal.Put(ctx, "intake-"+owned.plan.ID, raw, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Issue(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = controller.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Get(ctx, h.plan.Owner, h.plan.Project, owned.plan.ID)
	if err != nil || snapshot.State != "rejected" {
		t.Fatal(snapshot, err)
	}
	if fixture.renderer.calls.Load() != 0 {
		t.Fatal("restart issued work")
	}
}
