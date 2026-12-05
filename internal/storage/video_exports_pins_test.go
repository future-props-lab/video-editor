package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoExportPinsActualFrozenOriginalAcrossTimelineChanges(t *testing.T) {
	s, filesDB, root := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	body, err := os.ReadFile("../compositor/testdata/image.png")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	directory := filepath.Join(root, "accounts", "owner", "legacy-assets")
	if err = os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "source.png"), body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = filesDB.Exec(`INSERT INTO visual_assets(id,owner_user_id,video_editor_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES('source','owner',?,'source.png','Source','source.png',1,'image','image/png',?,0,?,?)`, p.ID, len(body), stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES('source',?,'ready','{}',?,'{}',0,?,?)`, p.ID, hex.EncodeToString(sum[:]), stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	timeline, err := s.TimelineSnapshot(ctx, "owner", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	json.Unmarshal(timeline.Document, &doc)
	clip := doc["tracks"].([]any)[0].(map[string]any)["clips"].([]any)[0].(map[string]any)
	clip["kind"] = "image"
	clip["assetId"] = "source"
	raw, _ := json.Marshal(doc)
	if _, err = s.db.Exec(`UPDATE video_editor_timelines SET document=? WHERE project_id=?`, string(raw), p.ID); err != nil {
		t.Fatal(err)
	}
	preview, err := s.ExportPreview(ctx, "owner", p.ID, input.PreviewInput)
	if err != nil || !preview.Ready {
		t.Fatal(preview, err)
	}
	input.Fingerprint = preview.Fingerprint
	task, owned, err := s.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error { return nil })
	if err != nil || owned == nil {
		t.Fatal(task, err)
	}
	var pins int
	if err = filesDB.QueryRow(`SELECT count(*) FROM asset_reference_pins p JOIN asset_reference_sets s ON s.id=p.reference_set_id WHERE s.owner_user_id='owner' AND s.service_id='video' AND s.resource_kind='export' AND s.resource_id=? AND p.asset_id='source'`, task.ID).Scan(&pins); err != nil || pins != 1 {
		t.Fatal("frozen original lacks physical export pin", pins, err)
	}
	// A later timeline revision drops the source, while the export owns the exact
	// previous document and keeps its independent physical reference.
	if _, err = s.db.Exec(`UPDATE video_editor_timelines SET document=replace(document,'source','unused'),revision=revision+1 WHERE project_id=?`, p.ID); err != nil {
		t.Fatal(err)
	}
	frozen, err := owned.Issue(ctx, func(context.Context) error { return nil })
	if err != nil || !strings.Contains(string(frozen.Document), `"assetId":"source"`) {
		t.Fatal("later edit changed frozen export input", string(frozen.Document), err)
	}
	if err = filesDB.QueryRow(`SELECT count(*) FROM asset_reference_pins WHERE asset_id='source'`).Scan(&pins); err != nil || pins != 1 {
		t.Fatal(pins, err)
	}
	if _, err = filesDB.Exec(`DELETE FROM visual_assets WHERE id='source'`); err == nil {
		t.Fatal("pinned original was deleted")
	}
}
func TestVideoExportPreparationRollsBackAfterLateRevocation(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	checks := 0
	_, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error {
		checks++
		if checks > 1 {
			return context.Canceled
		}
		return nil
	})
	if err == nil || handle != nil {
		t.Fatal("late revocation admitted export")
	}
	var tasks, pending int
	s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&tasks)
	filesDB.QueryRow(`SELECT count(*) FROM asset_reference_intents WHERE state='prepared'`).Scan(&pending)
	if tasks != 0 || pending != 0 {
		t.Fatal("confirmed revoked admission retained an active source", tasks, pending)
	}
	// Rollback leaves no live owner; a regular explicit attempt can still be
	// submitted with a different ID after authorization has been restored.
	input.RequestID = "after-revocation"
	if _, handle, err = s.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error { return nil }); err != nil || handle == nil {
		t.Fatal(err)
	}
}

func TestVideoExportLostPinDeliveryAckKeepsTaskAndDoesNotReturnExecutionOwner(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	p, input := exportProject(t, s.Projects)
	ctx := context.Background()
	if _, err := s.db.Exec(`CREATE TRIGGER hold_delivery BEFORE UPDATE ON video_reference_mutations WHEN NEW.state='delivered' BEGIN SELECT RAISE(ABORT,'synthetic lost ack'); END`); err != nil {
		t.Fatal(err)
	}
	task, handle, err := s.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error { return nil })
	if err == nil || handle != nil || task.ID == "" {
		t.Fatal("lost delivery acknowledgement granted execution", task, err)
	}
	var committed int
	if err = filesDB.QueryRow(`SELECT count(*) FROM asset_reference_sets WHERE service_id='video' AND resource_kind='export' AND resource_id=? AND resource_revision=0`, task.ID).Scan(&committed); err != nil || committed != 1 {
		t.Fatal("known pin completion lost", committed, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER hold_delivery`); err != nil {
		t.Fatal(err)
	}
	if err = s.References.ResumePending(ctx); err != nil {
		t.Fatal(err)
	}
	again, adopted, err := s.AdmitExport(ctx, "owner", p.ID, input, func(context.Context) error { return nil })
	if err != nil || adopted != nil || again.ID != task.ID {
		t.Fatal("reconciliation reissued unknown work", again, err)
	}
}
