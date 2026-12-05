package storage

import (
	"context"
	"testing"
)

func TestProjectMediaActivityIncludesLegacyAndUnknownOwnershipWithoutLeakingProof(t *testing.T) {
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
	blockers, err := s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, owned.plan.Descriptor.AssetID)
	if err != nil || len(blockers) != 1 || !blockers[0].Native || blockers[0].ControllerPhase != "reserved" {
		t.Fatal(blockers, err)
	}
	if blockers, err = s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, "another"); err != nil || len(blockers) != 0 {
		t.Fatal(blockers, err)
	}
	if _, err = s.db.Exec(`UPDATE video_go_media_attempts_v1 SET phase='future-unknown' WHERE task_id=?`, owned.plan.ID); err != nil {
		t.Fatal(err)
	}
	blockers, err = s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, "")
	if err != nil || len(blockers) != 1 || blockers[0].ControllerPhase != "future-unknown" {
		t.Fatal(blockers, err)
	}
	if _, err = s.db.Exec(`UPDATE video_go_media_attempts_v1 SET phase='completed',binding_sha256='bad' WHERE task_id=?`, owned.plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE video_editor_tasks SET status='completed' WHERE id=?`, owned.plan.ID); err != nil {
		t.Fatal(err)
	}
	blockers, err = s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, "another")
	if err != nil || len(blockers) != 1 || blockers[0].AssetID != "" || blockers[0].ControllerPhase != "binding_unknown" {
		t.Fatal("uncertain binding must protect all project assets", blockers, err)
	}
	if _, err = s.db.Exec(`DELETE FROM video_go_media_attempts_v1 WHERE task_id=?`, owned.plan.ID); err != nil {
		t.Fatal(err)
	}
	blockers, err = s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, "")
	if err != nil || len(blockers) != 0 {
		t.Fatal("completed legacy task blocked", blockers, err)
	}
	if _, err = s.db.Exec(`UPDATE video_editor_tasks SET status='queued' WHERE id=?`, owned.plan.ID); err != nil {
		t.Fatal(err)
	}
	blockers, err = s.MediaActivity(ctx, h.plan.Owner, h.plan.Project, owned.plan.Descriptor.AssetID)
	if err != nil || len(blockers) != 1 || blockers[0].Native {
		t.Fatal("legacy active task not preserved", blockers, err)
	}
	if _, err = s.MediaActivity(ctx, "foreign", h.plan.Project, ""); err == nil {
		t.Fatal("foreign owner read project media activity")
	}
}
