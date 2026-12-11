package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

func projectAssetChangesFixture(t *testing.T) (ProjectAssetChanges, *OwnedProjectMedia, *assets.Store, *sql.DB) {
	t.Helper()
	s, h, _, _, fixture := intakeControllerFixture(t)
	files := fixture.config.Originals.(*assets.Store)
	return ProjectAssetChanges{Projects: s.Projects, Originals: files}, h, files, fixture.publication.files
}
func assetPatchFor(t *testing.T, revision int64, fields string) contracts.AssetPatch {
	t.Helper()
	input, err := contracts.ParseAssetPatch([]byte(fmt.Sprintf(`{"expectedRevision":%d,%s}`, revision, fields)))
	if err != nil {
		t.Fatal(err)
	}
	return input
}
func currentAssetRevision(t *testing.T, s ProjectAssetChanges, h *OwnedProjectMedia) int64 {
	t.Helper()
	_, revision, err := assetMetadata(context.Background(), s.Projects.db, h.plan.Project, h.plan.Descriptor.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}
func TestProjectAssetRenameAndEffectsShareSourceCASButKeepImmutableOriginalVersion(t *testing.T) {
	s, h, files, _ := projectAssetChangesFixture(t)
	ctx := context.Background()
	before, err := files.Describe(ctx, h.plan.Owner, h.plan.Descriptor.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	revision := currentAssetRevision(t, s, h)
	input := assetPatchFor(t, revision, `"displayName":" 新名称 ","defaultEffects":{"chromaKey":{"enabled":"yes","similarity":"42"}}`)
	raw, err := s.PatchAsset(ctx, h.plan.Owner, h.plan.Project, before.ID, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	json.Unmarshal(raw, &out)
	if out["displayName"] != "新名称" || out["revision"] != float64(revision+1) {
		t.Fatal(string(raw))
	}
	after, err := files.Describe(ctx, h.plan.Owner, before.ID)
	if err != nil || after.DisplayName != "新名称" || after.Revision != before.Revision || after.StorageVersion != before.StorageVersion || after.StorageKey != before.StorageKey || after.ByteSize != before.ByteSize || after.OriginalFilename != before.OriginalFilename {
		t.Fatal(before, after, err)
	}
	var phase string
	var stored int64
	if err = s.Projects.db.QueryRow(`SELECT state,resource_revision FROM video_reference_mutations WHERE json_extract("change",'$.resource_kind')='file-name'`).Scan(&phase, &stored); err != nil || phase != "delivered" || stored != revision+1 {
		t.Fatal(phase, stored, err)
	}
	if _, err = s.PatchAsset(ctx, h.plan.Owner, h.plan.Project, before.ID, input, func(context.Context) error { return nil }); err == nil {
		t.Fatal("stale CAS accepted")
	}
	if _, err = s.PatchAsset(ctx, "foreign", h.plan.Project, before.ID, input, func(context.Context) error { return nil }); err == nil {
		t.Fatal("foreign owner accepted")
	}
	file, err := projectassetsVerifiedOriginal(t, h, files)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
}
func TestProjectAssetChangesLateRevocationAndIgnoredRowsLeaveSourceAndOriginalIntact(t *testing.T) {
	for _, mode := range []string{"revoked", "ignored-source", "ignored-marker", "ignored-output-clear"} {
		t.Run(mode, func(t *testing.T) {
			s, h, files, _ := projectAssetChangesFixture(t)
			ctx := context.Background()
			revision := currentAssetRevision(t, s, h)
			original, _ := files.Describe(ctx, h.plan.Owner, h.plan.Descriptor.AssetID)
			count := 0
			fresh := func(context.Context) error {
				count++
				if mode == "revoked" && count == 2 {
					return errors.New("synthetic late revocation")
				}
				return nil
			}
			sql := map[string]string{"ignored-source": `CREATE TRIGGER ignored_asset_update BEFORE UPDATE ON video_editor_asset_metadata BEGIN SELECT RAISE(IGNORE); END`, "ignored-marker": `CREATE TRIGGER ignored_asset_marker BEFORE UPDATE ON video_reference_mutations WHEN NEW.state='commit' BEGIN SELECT RAISE(IGNORE); END`, "ignored-output-clear": `CREATE TRIGGER ignored_asset_output BEFORE UPDATE OF output_asset_id ON video_editor_tasks BEGIN SELECT RAISE(IGNORE); END`}[mode]
			if mode == "ignored-output-clear" {
				if _, err := s.Projects.db.Exec(`UPDATE video_editor_tasks SET output_asset_id=? WHERE id=?`, original.ID, h.plan.ID); err != nil {
					t.Fatal(err)
				}
			}
			if sql != "" {
				if _, err := s.Projects.db.Exec(sql); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if mode == "ignored-output-clear" {
				err = s.RemoveAsset(ctx, h.plan.Owner, h.plan.Project, original.ID, fresh)
			} else {
				_, err = s.PatchAsset(ctx, h.plan.Owner, h.plan.Project, original.ID, assetPatchFor(t, revision, `"displayName":"changed"`), fresh)
			}
			if err == nil {
				t.Fatal("acknowledged ignored mutation")
			}
			after, err := files.Describe(ctx, h.plan.Owner, original.ID)
			if err != nil || after.DisplayName != original.DisplayName || currentAssetRevision(t, s, h) != revision {
				t.Fatal(after, revision, err)
			}
			var pins int
			if err = h.store.Projects.References.ResumePending(ctx); err != nil {
				t.Fatal(err)
			}
			// Source aborted marker must deliver the accepted pin, never delete its original.
			if err = h.store.db.QueryRow(`SELECT count(*) FROM video_reference_mutations WHERE state IN ('commit','preparing','prepared')`).Scan(&pins); err != nil || pins != 0 {
				t.Fatal(pins, err)
			}
		})
	}
}
func TestProjectAssetDeleteRetainsTasksAndUsesComponentDeletionReceipt(t *testing.T) {
	s, h, files, ledger := projectAssetChangesFixture(t)
	ctx := context.Background()
	asset := h.plan.Descriptor.AssetID
	if _, err := s.Projects.db.Exec(`UPDATE video_editor_tasks SET output_asset_id=? WHERE id=?`, asset, h.plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAsset(ctx, h.plan.Owner, h.plan.Project, asset, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Describe(ctx, h.plan.Owner, asset); err == nil {
		t.Fatal("original still visible")
	}
	var n int
	var output *string
	var status string
	if err := s.Projects.db.QueryRow(`SELECT output_asset_id,status FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&output, &status); err != nil || output != nil || status != "cancelled" {
		t.Fatal(output, status, err)
	}
	if err := s.Projects.db.QueryRow(`SELECT count(*) FROM video_editor_asset_metadata WHERE asset_id=?`, asset).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if err := s.Projects.db.QueryRow(`SELECT count(*) FROM video_reference_mutations WHERE state='delivered' AND deleted=1`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := ledger.QueryRow(`SELECT count(*) FROM asset_file_deletions WHERE asset_id=?`, asset).Scan(&n); err != nil || n != 1 {
		t.Fatal("missing original deletion journal", n, err)
	}
}
func TestProjectAssetDeleteRefusesTimelineUnknownAndOrphanActivityIncludingLateRace(t *testing.T) {
	for _, mode := range []string{"clip", "font", "unknown-media", "orphan-media", "unknown-task", "unsettled-dispatch", "late-activity"} {
		t.Run(mode, func(t *testing.T) {
			s, h, files, _ := projectAssetChangesFixture(t)
			ctx := context.Background()
			asset := h.plan.Descriptor.AssetID
			apply := func() {
				var err error
				switch mode {
				case "clip", "font":
					field := "assetId"
					if mode == "font" {
						field = "fontAssetId"
					}
					_, err = s.Projects.db.Exec(`UPDATE video_editor_timelines SET document=? WHERE project_id=?`, fmt.Sprintf(`{"tracks":[{"clips":[{"%s":"%s"}]}]}`, field, asset), h.plan.Project)
				case "unknown-media":
					_, err = s.Projects.db.Exec(`UPDATE video_go_media_attempts_v1 SET phase='future' WHERE task_id=?`, h.plan.ID)
				case "orphan-media":
					_, err = s.Projects.db.Exec(`INSERT INTO video_media_dispatches(task_id,owner_user_id,project_id,asset_id,historical,checked_at) VALUES('orphan',?,?,?,0,?)`, h.plan.Owner, h.plan.Project, asset, stamp())
				case "unsettled-dispatch":
					_, err = s.Projects.db.Exec(`INSERT INTO video_render_dispatches(task_id,owner_user_id,project_id,frozen,settled,checked_at) VALUES('orphan',?,?,'{}',0,?)`, h.plan.Owner, h.plan.Project, stamp())
				default:
					_, err = s.Projects.db.Exec(`INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,cancel_requested,revision,created_at,updated_at) VALUES('unknown',?,?,'unknown','future','unknown',0,'{}','{}','{}',0,0,?,?)`, h.plan.Owner, h.plan.Project, stamp(), stamp())
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode != "late-activity" {
				apply()
			}
			calls := 0
			fresh := func(context.Context) error {
				calls++
				if mode == "late-activity" && calls == 2 {
					apply()
				}
				return nil
			}
			err := s.RemoveAsset(ctx, h.plan.Owner, h.plan.Project, asset, fresh)
			var problem *fault.Error
			if !errors.As(err, &problem) || problem.Code != "asset_in_use" {
				t.Fatal(err)
			}
			if _, err = files.Describe(ctx, h.plan.Owner, asset); err != nil {
				t.Fatal(err)
			}
			if currentAssetRevision(t, s, h) < 0 {
				t.Fatal("lost metadata")
			}
		})
	}
}
func TestProjectAssetConcurrentRenameCASHasSingleWinner(t *testing.T) {
	s, h, files, _ := projectAssetChangesFixture(t)
	revision := currentAssetRevision(t, s, h)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := range 8 {
		wg.Go(func() {
			_, err := s.PatchAsset(context.Background(), h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, assetPatchFor(t, revision, fmt.Sprintf(`"displayName":"name-%d"`, i)), func(context.Context) error { return nil })
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins != 1 || currentAssetRevision(t, s, h) != revision+1 {
		t.Fatal(wins)
	}
	a, err := files.Describe(context.Background(), h.plan.Owner, h.plan.Descriptor.AssetID)
	if err != nil || !strings.HasPrefix(a.DisplayName, "name-") {
		t.Fatal(a, err)
	}
}

func projectassetsVerifiedOriginal(t *testing.T, h *OwnedProjectMedia, files *assets.Store) (*os.File, error) {
	t.Helper()
	a, err := files.Describe(context.Background(), h.plan.Owner, h.plan.Descriptor.AssetID)
	if err != nil {
		return nil, err
	}
	return projectassets.ReadVerifiedOriginal(context.Background(), files, h.plan.Owner, h.plan.Project, projectassets.OriginalFact{Original: projectassets.OriginalFrom(a), Description: descriptionForMediaPlan(h.plan)})
}

func TestProjectAssetDeletePreservesAllCurrentHistoricalAndRecoveryPins(t *testing.T) {
	for _, kind := range []string{"project", "history", "output", "recovery"} {
		t.Run(kind, func(t *testing.T) {
			s, h, files, ledger := projectAssetChangesFixture(t)
			ctx := context.Background()
			if _, err := ledger.Exec(`INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES('foreign-set',?,'thought',?,'foreign-resource',0,1,0,?)`, h.plan.Owner, kind, stamp()); err != nil {
				t.Fatal(err)
			}
			if _, err := ledger.Exec(`INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES('foreign-set',?,?)`, h.plan.Descriptor.AssetID, h.plan.Owner); err != nil {
				t.Fatal(err)
			}
			err := s.RemoveAsset(ctx, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, func(context.Context) error { return nil })
			var public *fault.Error
			if !errors.As(err, &public) || public.Code != "asset_in_use" {
				t.Fatal(err)
			}
			if _, err = files.Describe(ctx, h.plan.Owner, h.plan.Descriptor.AssetID); err != nil {
				t.Fatal(err)
			}
			var count int
			if err = ledger.QueryRow(`SELECT count(*) FROM asset_reference_pins WHERE reference_set_id='foreign-set'`).Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
		})
	}
}
