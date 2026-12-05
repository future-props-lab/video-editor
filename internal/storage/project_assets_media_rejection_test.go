package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func TestProjectMediaQueuedCancelChecksBindingBeforeKnownUnissuedSettlement(t *testing.T) {
	for _, mutated := range []bool{false, true} {
		t.Run(map[bool]string{false: "known-cancel", true: "foreign-kind"}[mutated], func(t *testing.T) {
			s, h, observation, publication, files := publishedNativeIntake(t)
			ctx := context.Background()
			registration, err := h.PrepareRegistration(ctx, observation)
			if err != nil {
				t.Fatal(err)
			}
			handles, err := registration.Register(ctx, publication, files, func(context.Context) error { return nil })
			if err != nil || len(handles) != 1 {
				t.Fatal(handles, err)
			}
			owned := handles[0]
			if _, err = s.db.Exec(`UPDATE video_editor_tasks SET cancel_requested=1,revision=revision+1 WHERE id=?`, owned.plan.ID); err != nil {
				t.Fatal(err)
			}
			if mutated {
				if _, err = s.db.Exec(`UPDATE video_editor_tasks SET kind='render' WHERE id=?`, owned.plan.ID); err != nil {
					t.Fatal(err)
				}
			}
			_, err = owned.Issue(ctx, func(context.Context) error { return nil })
			if mutated {
				if err == nil || errors.Is(err, context.Canceled) {
					t.Fatal("cancel bypassed the frozen task binding", err)
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			raw, err := owned.Receipt(projectassets.MediaObservation{Status: "cancelled", Result: projectassets.MediaResult{Variants: map[string]projectassets.DerivedFile{}}, Problem: "素材处理未开始，原件已保留"})
			if err != nil {
				t.Fatal(err)
			}
			err = owned.RejectUnissued(ctx, raw)
			if mutated {
				if err == nil {
					t.Fatal("foreign task was settled by cancellation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var status, phase string
			if err = s.db.QueryRow(`SELECT t.status,n.phase FROM video_editor_tasks t JOIN video_go_media_attempts_v1 n ON n.task_id=t.id WHERE t.id=?`, owned.plan.ID).Scan(&status, &phase); err != nil || status != "cancelled" || phase != "cancelled" {
				t.Fatal(status, phase, err)
			}
		})
	}
}
