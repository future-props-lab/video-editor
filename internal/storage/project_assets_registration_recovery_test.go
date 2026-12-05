package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"testing"
)

func TestProjectAssetRegistrationRecoveryNeverReclaimsExecution(t *testing.T) {
	for _, state := range []string{"unregistered", "reserved", "issued"} {
		t.Run(state, func(t *testing.T) {
			s, h, observation, publication, files := publishedNativeIntake(t)
			ctx := context.Background()
			r, err := h.PrepareRegistration(ctx, observation)
			if err != nil {
				t.Fatal(err)
			}
			proof := r.Receipt()
			var handle *OwnedProjectMedia
			if state != "unregistered" {
				handles, err := r.Register(ctx, publication, files, func(context.Context) error { return nil })
				if err != nil || len(handles) != 1 {
					t.Fatal(len(handles), err)
				}
				handle = handles[0]
				if _, err = s.db.Exec(`UPDATE video_editor_asset_metadata SET default_effects='{"gain":0.5}',revision=revision+1 WHERE asset_id=?`, handle.plan.Descriptor.AssetID); err != nil {
					t.Fatal(err)
				}
				if state == "issued" {
					if _, err = handle.Issue(ctx, func(context.Context) error { return nil }); err != nil {
						t.Fatal(err)
					}
				}
			}
			// Recovery only receives journal evidence, never the live handle.
			for range 2 {
				if err = s.RestoreRegistration(ctx, proof, publication, files); err != nil {
					t.Fatal(err)
				}
			}
			var source, phase, task, metadata, effects string
			if err = s.db.QueryRow(`SELECT i.state,n.phase FROM video_asset_intakes i JOIN video_go_asset_intakes_v1 n ON n.intake_id=i.id WHERE i.id=?`, h.plan.ID).Scan(&source, &phase); err != nil || source != "settled" || phase != "registered" {
				t.Fatal(source, phase, err)
			}
			if err = s.db.QueryRow(`SELECT n.phase,t.status,m.processing_status,m.default_effects FROM video_go_media_attempts_v1 n JOIN video_editor_tasks t ON t.id=n.task_id JOIN video_media_dispatches d ON d.task_id=t.id JOIN video_editor_asset_metadata m ON m.asset_id=d.asset_id WHERE n.intake_id=?`, h.plan.ID).Scan(&phase, &task, &metadata, &effects); err != nil {
				t.Fatal(err)
			}
			if state == "issued" {
				if phase != "issued" || task != "running" || metadata != "processing" {
					t.Fatal(phase, task, metadata)
				}
			} else if phase != "cancelled" || task != "cancelled" || metadata != "failed" {
				t.Fatal(phase, task, metadata)
			}
			if state != "unregistered" && effects != "{\"gain\":0.5}" {
				t.Fatal("recovery overwrote user effects", effects)
			}
			file, err := projectassets.ReadVerifiedOriginal(ctx, files, h.plan.Owner, h.plan.Project, observation.Originals[0])
			if err != nil {
				t.Fatal("recovery lost original", err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProjectAssetRegistrationRejectsLateRevocationBeforeSourceWrite(t *testing.T) {
	s, h, observation, publication, files := publishedNativeIntake(t)
	r, err := h.PrepareRegistration(context.Background(), observation)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	revoked := errors.New("revoked after original verification")
	handles, err := r.Register(context.Background(), publication, files, func(context.Context) error {
		calls++
		if calls == 2 {
			return revoked
		}
		return nil
	})
	if !errors.Is(err, revoked) || len(handles) != 0 || calls != 2 {
		t.Fatal(handles, err, calls)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	read, err := s.Get(context.Background(), h.plan.Owner, h.plan.Project, h.plan.ID)
	if err != nil || read.State != "pending" {
		t.Fatal(read, err)
	}
}

func TestProjectAssetRegistrationProofIsImmutableAndForeignNonceCannotRestore(t *testing.T) {
	s, h, observation, publication, files := publishedNativeIntake(t)
	ctx := context.Background()
	r, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	observation.Originals[0].Original.ID = "changed"
	if _, err = r.Register(ctx, publication, files, func(context.Context) error { return nil }); err != nil {
		t.Fatal("caller mutation changed registration", err)
	}
	var forged registrationEvidence
	if err = json.Unmarshal(r.Receipt(), &forged); err != nil {
		t.Fatal(err)
	}
	forged.Media[0].Nonce = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	raw, _ := json.Marshal(forged)
	if err = s.RestoreRegistration(ctx, raw, publication, files); err == nil {
		t.Fatal("forged journal proof accepted")
	}
	var status string
	if err = s.db.QueryRow(`SELECT status FROM video_editor_tasks`).Scan(&status); err != nil || status != "queued" {
		t.Fatal(status, err)
	}
}
