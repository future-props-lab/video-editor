package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/schema"
)

func sourceSQL(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.Exec(q, args...); e != nil {
		t.Fatal(e)
	}
}
func sourceDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	dir, e := filepath.EvalSymlinks(filepath.Dir(path))
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(dir, 0700)
	path = filepath.Join(dir, filepath.Base(path))
	db, e := sqlite.Create(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	if e = sqlite.Apply(context.Background(), db, "video", schema.Registries()["video"][:sourceLedgerLength]); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Required unrelated columns get neutral synthetic values. These are real
// frozen-schema rows, not an oracle for all HTTP/Pydantic validation rules.
func sourceRow(t *testing.T, db *sql.DB, table string, values map[string]any) {
	t.Helper()
	rows, e := db.Query("PRAGMA table_info(" + quote(table) + ")")
	if e != nil {
		t.Fatal(e)
	}
	cols := []string{}
	args := []any{}
	for rows.Next() {
		var cid, nn, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &nn, &def, &pk) != nil {
			t.Fatal("columns")
		}
		v, ok := values[name]
		if !ok && (nn == 0 || def != nil) {
			continue
		}
		if !ok {
			switch kind {
			case "INTEGER", "BOOLEAN":
				v = 0
			case "JSON":
				v = "{}"
			default:
				v = "synthetic"
				if name == "state" {
					switch table {
					case "video_asset_intakes", "video_motion_handoffs":
						v = "pending"
					case "video_import_batches":
						v = "staging"
					case "video_segment_deliveries":
						v = "preparing"
					case "video_reference_mutations":
						v = "prepared"
					}
				}
			}
		}
		cols = append(cols, quote(name))
		args = append(args, v)
	}
	rows.Close()
	sourceSQL(t, db, "INSERT INTO "+quote(table)+"("+strings.Join(cols, ",")+") VALUES("+strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")+")", args...)
}
func sourceProjects(t *testing.T, db *sql.DB) {
	sourceRow(t, db, "video_editor_projects", map[string]any{"id": "project-a", "owner_user_id": "owner-a"})
	sourceRow(t, db, "video_editor_projects", map[string]any{"id": "project-b", "owner_user_id": "owner-b"})
}
func sourceTask(t *testing.T, db *sql.DB, id, kind, request, detail string) {
	sourceRow(t, db, "video_editor_tasks", map[string]any{"id": id, "owner_user_id": "owner-a", "project_id": "project-a", "request_id": id, "kind": kind, "status": "cancelled", "cancel_requested": 1, "request_payload": request, "result_detail": detail, "snapshot_document": `{"tracks":[{"clips":[{"assetId":"historical-input","fontAssetId":"historical-font"}]}]}`})
}
func completeVideoRows(t *testing.T, db *sql.DB) {
	sourceProjects(t, db)
	sourceRow(t, db, "video_editor_timelines", map[string]any{"project_id": "project-a", "document": `{"tracks":[{"hidden":true,"clips":[{"assetId":"current","fontAssetId":"font-current","muted":true}]}],"assetOrganization":{"rootAssetIds":["organized-root"],"folders":[{"assetIds":["organized-folder"]}]},"ignored":{"assetId":"not-a-slot"}}`})
	sourceRow(t, db, "video_editor_timelines", map[string]any{"project_id": "project-b", "document": `{"tracks":[{"clips":[{"assetId":"other-owner"}]}]}`})
	sourceRow(t, db, "video_editor_asset_metadata", map[string]any{"asset_id": "metadata-only", "project_id": "project-a", "proxy_filename": "private-proxy.mp4", "thumbnail_filename": "private-thumb.png", "waveform_filename": "private-wave.json", "probe": `{"id":"probe-not-asset"}`, "default_effects": `{"chromaKey":{"keyColor":"#00ff00"}}`})
	sourceRow(t, db, "video_editor_asset_metadata", map[string]any{"asset_id": "other-owned-metadata", "project_id": "project-b"})
	sourceTask(t, db, "task-media", "media", `{"assetId":"media-original"}`, `{}`)
	sourceTask(t, db, "task-bake", "asset_bake", `{"assetId":"bake-original"}`, `{"sourceAssetId":"bake-previous","outputFilename":"baked.png"}`)
	sourceSQL(t, db, `UPDATE video_editor_tasks SET output_asset_id='output-original' WHERE id='task-bake'`)
	sourceTask(t, db, "task-render", "render", `{}`, `{"outputFilename":"render.mp4"}`)
	sourceTask(t, db, "task-preview", "preview_render", `{}`, `{"retired":true}`)
	sourceTask(t, db, "task-merge", "clip_merge", `{"clipIds":["clip-not-asset"]}`, `{"source":{"clips":[{"assetId":"merge-input"}],"neighbors":[{"fontAssetId":"merge-neighbor-font"}]},"sourceAssets":[["merge-fingerprint","opaque-sha",0]]}`)
	sourceTask(t, db, "task-segment", "segment_export", `{"target":{"projectId":"visual-existing"},"segments":[{"clipId":"segment-clip-not-asset"}]}`, `{"targetProjectId":"visual-target","segments":[{"assetId":"segment-queued-source","status":"queued"},{"assetId":"segment-output","status":"completed","outputFilename":"segment.mp4"}],"results":[{"assetId":"segment-result"}]}`)
	sourceRow(t, db, "video_editor_operation_batches", map[string]any{"id": "ops-a", "owner_user_id": "owner-a", "project_id": "project-a", "request_id": "ops-a", "operations": `[{"type":"addTrack","track":{"clips":[{"assetId":"op-track"}]}},{"type":"addClip","clip":{"assetId":"op-clip","fontAssetId":"op-font"}},{"type":"updateClip","patch":{"fontAssetId":"op-new-font","assetId":"ignored-update-asset"}},{"type":"restoreClipStates","clips":[{"assetId":"op-restore"}]},{"type":"setAssetOrganization","organization":{"rootAssetIds":["op-organized"]}},{"type":"applyClipMerge","taskId":"task-merge"},{"type":"updateTrack","patch":{"clips":[{"assetId":"ignored-update-track"}]}}]`})
	sourceRow(t, db, "video_render_dispatches", map[string]any{"task_id": "task-render", "owner_user_id": "owner-a", "project_id": "project-a", "frozen": `{"document":{"tracks":[{"clips":[{"assetId":"frozen-document"}]}]},"files":[{"id":"frozen-file","sha256":"opaque"}]}`})
	sourceRow(t, db, "video_render_dispatches", map[string]any{"task_id": "task-bake", "owner_user_id": "owner-a", "project_id": "project-a", "frozen": `{"image_bake":{"keyColor":"#00ff00"},"files":[{"id":"frozen-image"}]}`})
	sourceRow(t, db, "video_render_dispatches", map[string]any{"task_id": "task-segment", "owner_user_id": "owner-a", "project_id": "project-a", "frozen": `{"segments":[{"asset_id":"frozen-segment"}],"files":[{"id":"frozen-segment"}],"target":{"project_id":"visual-frozen-target"}}`})
	sourceRow(t, db, "video_media_dispatches", map[string]any{"task_id": "old-media-without-task", "owner_user_id": "owner-a", "project_id": "project-a", "asset_id": "historical-media", "historical": 1})
	sourceRow(t, db, "video_asset_intakes", map[string]any{"id": "intake-a", "owner_user_id": "owner-a", "project_id": "project-a", "assertion": "private-do-not-yield", "target_path": "/_internal/v1/video-project-assets/project-a/writes/intake-a/upload/digest"})
	sourceRow(t, db, "video_motion_handoffs", map[string]any{"id": "motion-a", "owner_user_id": "owner-a", "project_id": "project-a", "payload": `{"remote_id":"motion-transfer","format":"mp4","duration_us":42}`, "output_descriptor": `{"filename":"private-motion.mp4","sha256":"not-an-asset"}`, "output_asset_id": "motion-output"})
	sourceRow(t, db, "video_segment_deliveries", map[string]any{"task_id": "task-segment", "owner_user_id": "owner-a", "project_id": "project-a"})
	sourceRow(t, db, "video_import_batches", map[string]any{"owner_user_id": "owner-a", "batch_id": "import-a", "result": `{"project":{"id":"historical-deleted-project","sourceProjectId":"galgame-origin","sourceApplication":"galgame"},"document":{"assetOrganization":{"rootAssetIds":["import-organized"]}},"asset_ids":["import-original"]}`})
	sourceRow(t, db, "video_migration_receipts", map[string]any{"owner_user_id": "owner-a", "run_id": "run-a", "dataset": "history", "batch_id": "batch-a", "receipt": `{"record_count":1,"sha256":"not-an-asset","owner_id":"owner-a"}`})
	sourceRow(t, db, "video_reference_mutations", map[string]any{"owner_user_id": "owner-a", "request_id": "mutation-a", "asset_intent_id": "private-intent", "change": `{"resource_kind":"file-removal","resource_id":"removed-original","asset_ids":[],"video_file_removal":{"project_id":"project-a","render_id":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"}}`})
	sourceRow(t, db, "video_reference_mutations", map[string]any{"owner_user_id": "owner-a", "request_id": "mutation-project", "change": `{"resource_kind":"project","resource_id":"deleted-project","asset_ids":["historical-retained"],"carried_asset_ids":["historical-carried"],"metadata_asset_ids":["historical-metadata"]}`})
	sourceSQL(t, db, `CREATE TABLE unknown_history(owner_user_id TEXT,payload TEXT); INSERT INTO unknown_history VALUES('owner-b','private-unknown-row')`)
}
func collectVideo(t *testing.T, db *sql.DB) (SourceBusinessSummary, []SourceBusinessFact) {
	t.Helper()
	facts := []SourceBusinessFact{}
	s, e := selectSourceBusiness(context.Background(), db, "owner-a", func(f SourceBusinessFact) error { facts = append(facts, f); return nil })
	if e != nil {
		t.Fatal(e)
	}
	return s, facts
}
func TestSourceBusinessCompleteFiniteHistoryAndOwnerClosure(t *testing.T) {
	db := sourceDB(t, filepath.Join(t.TempDir(), "source.db"))
	completeVideoRows(t, db)
	s, facts := collectVideo(t, db)
	if !s.DatabaseReferencesComplete || s.SourceAttested || s.BundleComplete || s.ArchiveTables["unknown_history"] != 1 || len(s.Rows) != 13 {
		t.Fatalf("closure: %+v", s)
	}
	got := map[string]SourceBusinessFact{}
	for _, f := range facts {
		if f.OwnerID != "owner-a" {
			t.Fatal("cross-owner yield")
		}
		got[f.ID] = f
	}
	for _, id := range []string{"current", "font-current", "organized-root", "organized-folder", "metadata-only", "historical-input", "historical-font", "media-original", "bake-original", "bake-previous", "output-original", "merge-input", "merge-neighbor-font", "merge-fingerprint", "segment-queued-source", "segment-output", "segment-result", "op-track", "op-clip", "op-font", "op-new-font", "op-restore", "op-organized", "frozen-document", "frozen-file", "frozen-image", "frozen-segment", "historical-media", "intake-a", "motion-transfer", "motion-output", "import-original", "import-organized", "removed-original", "historical-retained", "historical-carried", "historical-metadata", "private-intent", "visual-existing", "visual-frozen-target", "galgame-origin"} {
		if _, ok := got[id]; !ok {
			t.Errorf("missing synthetic slot %s", id)
		}
	}
	for _, id := range []string{"other-owner", "other-owned-metadata", "private-do-not-yield", "private-unknown-row", "not-a-slot", "probe-not-asset", "ignored-update-asset", "ignored-update-track", "clip-not-asset", "segment-clip-not-asset", "private-motion.mp4"} {
		if _, ok := got[id]; ok {
			t.Errorf("selected non-slot %s", id)
		}
	}
	if got["segment-output"].TargetService != "visual" || got["segment-output"].TargetProjectID != "visual-target" || got["segment-queued-source"].TargetService != "video" || got["import-original"].ProjectID != "historical-deleted-project" || got["aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"].Kind != "asset_write_receipt" {
		t.Fatal("wrong service/project assignment")
	}
	if _, e := json.Marshal(facts[0]); e == nil {
		t.Fatal("private fact serialized")
	}
	if strings.Contains(fmt.Sprint(facts[0]), "owner-a") {
		t.Fatal("private format")
	}
	encoded, _ := json.Marshal(s)
	for _, private := range []string{"owner-a", "project-a", "private-proxy", "current", "private-intent"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("summary leak")
		}
	}
	again, _ := collectVideo(t, db)
	if again.SHA256 != s.SHA256 {
		t.Fatal("unstable digest")
	}
}
func sourceEvidence(t *testing.T, path string) sourcebusiness.FileEvidence {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return sourcebusiness.FileEvidence{Path: path, Bytes: int64(len(b)), SHA256: hashString(b)}
}
func sourceFixture(t *testing.T) (sourcebusiness.Request, *sql.DB) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(root, "frozen")
	scratch := filepath.Join(root, "scratch")
	os.Mkdir(source, 0700)
	os.Mkdir(scratch, 0700)
	path := filepath.Join(source, filepath.FromSlash(SourceBusinessPath))
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	db := sourceDB(t, path)
	return sourcebusiness.Request{SnapshotRoot: source, Database: sourcebusiness.FileEvidence{Path: path}, Manifest: sourcebusiness.FileEvidence{Path: filepath.Join(root, "manifest.json")}, TempDir: scratch}, db
}
func freezeFixture(t *testing.T, q sourcebusiness.Request, db *sql.DB) sourcebusiness.Request {
	t.Helper()
	if e := db.Close(); e != nil {
		t.Fatal(e)
	}
	os.Chmod(q.Database.Path, 0400)
	q.Database = sourceEvidence(t, q.Database.Path)
	b, _ := json.Marshal(map[string]any{"files": map[string]any{SourceBusinessPath: map[string]any{"bytes": q.Database.Bytes, "sha256": q.Database.SHA256, "mode": 0400}}, "symlinks": map[string]string{}})
	if e := os.WriteFile(q.Manifest.Path, b, 0600); e != nil {
		t.Fatal(e)
	}
	q.Manifest = sourceEvidence(t, q.Manifest.Path)
	return q
}
func TestSourceBusinessRealPublicReaderAttestsOnlyWholeSuccess(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	q = freezeFixture(t, q, db)
	var facts int
	s, e := ReadSourceBusiness(context.Background(), SourceBusinessReader(), q, "owner-a", func(SourceBusinessFact) error { facts++; return nil })
	if e != nil || !s.SourceAttested || !s.DatabaseReferencesComplete || s.BundleComplete || facts == 0 || s.Source.DatabaseSHA256 != q.Database.SHA256 {
		t.Fatal("attested selector", e)
	}
	before := sourceEvidence(t, q.Database.Path)
	s, e = ReadSourceBusiness(context.Background(), SourceBusinessReader(), q, "owner-a", func(SourceBusinessFact) error { return errors.New("synthetic yield rejected") })
	if e == nil || s.SourceAttested {
		t.Fatal("yield failure attested")
	}
	if after := sourceEvidence(t, q.Database.Path); after != before {
		t.Fatal("source written")
	}
	names, e := os.ReadDir(q.TempDir)
	if e != nil || len(names) != 0 {
		t.Fatal("scratch leak", e)
	}
}
