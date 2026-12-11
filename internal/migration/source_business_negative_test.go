package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
)

func TestSourceBusinessSettledDispatchTombstones(t *testing.T) {
	for _, preview := range []bool{false, true} {
		t.Run(map[bool]string{false: "render", true: "preview"}[preview], func(t *testing.T) {
			_, db := sourceFixture(t)
			completeVideoRows(t, db)
			frozen, kind := "{}", "render"
			if preview {
				frozen, kind = `{"preview":true}`, "preview_render"
			}
			sourceSQL(t, db, `UPDATE video_editor_tasks SET kind=? WHERE id='task-render'`, kind)
			sourceSQL(t, db, `UPDATE video_render_dispatches SET settled=1,frozen=? WHERE task_id='task-render'`, frozen)
			s, _ := collectVideo(t, db)
			if !s.DatabaseReferencesComplete {
				t.Fatal("terminal tombstone unresolved")
			}
			sourceSQL(t, db, `UPDATE video_render_dispatches SET settled=0 WHERE task_id='task-render'`)
			if _, e := selectSourceBusiness(context.Background(), db, "owner-a", func(SourceBusinessFact) error { return nil }); e == nil {
				t.Fatal("unsettled empty request accepted")
			}
			sourceSQL(t, db, `UPDATE video_render_dispatches SET settled=1 WHERE task_id='task-render'`)
			sourceSQL(t, db, `UPDATE video_editor_tasks SET status='running' WHERE id='task-render'`)
			if _, e := selectSourceBusiness(context.Background(), db, "owner-a", func(SourceBusinessFact) error { return nil }); e == nil {
				t.Fatal("active task cleared request accepted")
			}
		})
	}
}

func TestSourceBusinessRejectsDamagedOrCrossOwnerFacts(t *testing.T) {
	cases := map[string]func(*testing.T, *sql.DB){
		"ledger": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE _fpl_service_schema SET checksum='changed' WHERE position=0`)
		},
		"column_drift": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `ALTER TABLE video_editor_tasks ADD COLUMN unknown_asset TEXT`)
		},
		"missing_table": func(t *testing.T, d *sql.DB) { sourceSQL(t, d, `DROP TABLE video_asset_intakes`) },
		"empty_owner":   func(t *testing.T, d *sql.DB) { sourceSQL(t, d, `UPDATE video_asset_intakes SET owner_user_id=''`) },
		"empty_project": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `PRAGMA foreign_keys=OFF`)
			sourceSQL(t, d, `UPDATE video_asset_intakes SET project_id=''`)
		},
		"row_owner": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_asset_intakes SET owner_user_id='owner-b'`)
		},
		"timeline_asset_owner": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_editor_timelines SET document='{"tracks":[{"clips":[{"assetId":"other-owned-metadata"}]}]}' WHERE project_id='project-a'`)
		},
		"import_project_owner": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_import_batches SET result='{"project":{"id":"project-b"},"asset_ids":["original"]}'`)
		},
		"mutation_project_owner": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_reference_mutations SET change='{"resource_kind":"project","resource_id":"project-b","asset_ids":[]}'`)
		},
		"mutation_asset_owner": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_reference_mutations SET change='{"resource_kind":"file-name","resource_id":"other-owned-metadata","asset_ids":[],"video_file_rename":{"project_id":"project-a","display_name":"label"}}'`)
		},
		"dispatch_task_owner": func(t *testing.T, d *sql.DB) {
			sourceRow(t, d, "video_editor_tasks", map[string]any{"id": "other-task", "owner_user_id": "owner-b", "project_id": "project-b", "kind": "render", "request_id": "other-task"})
			sourceSQL(t, d, `UPDATE video_render_dispatches SET task_id='other-task' WHERE task_id='task-render'`)
		},
		"merge_task_owner": func(t *testing.T, d *sql.DB) {
			sourceRow(t, d, "video_editor_tasks", map[string]any{"id": "other-task", "owner_user_id": "owner-b", "project_id": "project-b", "kind": "clip_merge", "request_id": "other-task"})
			sourceSQL(t, d, `UPDATE video_editor_operation_batches SET operations='[{"type":"applyClipMerge","taskId":"other-task"}]'`)
		},
		"bad_json": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_editor_tasks SET result_detail='{broken'`)
		},
		"duplicate_json": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_editor_timelines SET document='{"tracks":[],"tracks":[{"clips":[{"assetId":"hidden-duplicate"}]}]}'`)
		},
		"missing_frozen_file_id": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_render_dispatches SET frozen='{"document":{},"files":[{"sha256":"not-an-original-id"}]}'`)
		},
		"bad_slot_shape": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_editor_timelines SET document='{"tracks":[{"clips":[{"assetId":100}]}]}'`)
		},
		"json_limit": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `UPDATE video_editor_tasks SET result_detail=?`, strings.Repeat(" ", maxSourceCell+1))
		},
		"orphan_metadata": func(t *testing.T, d *sql.DB) {
			sourceSQL(t, d, `PRAGMA foreign_keys=OFF`)
			sourceSQL(t, d, `UPDATE video_editor_asset_metadata SET project_id='missing-project'`)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			db := sourceDB(t, filepath.Join(t.TempDir(), "source.db"))
			completeVideoRows(t, db)
			mutate(t, db)
			s, e := selectSourceBusiness(context.Background(), db, "owner-a", func(SourceBusinessFact) error { return nil })
			if e == nil || s.DatabaseReferencesComplete {
				t.Fatal("invalid source accepted")
			}
		})
	}
}
func TestSourceBusinessUnknownFactsStayArchiveNotExecutionOrClosure(t *testing.T) {
	db := sourceDB(t, filepath.Join(t.TempDir(), "source.db"))
	completeVideoRows(t, db)
	sourceSQL(t, db, `UPDATE video_editor_tasks SET kind='unknown_kind',request_payload='{"asset_id":"unknown-not-a-known-slot"}' WHERE id='task-media'`)
	sourceSQL(t, db, `UPDATE video_editor_operation_batches SET operations='[{"type":"unknownOperation","assetId":"unknown-not-a-known-slot"}]'`)
	sourceSQL(t, db, `UPDATE video_render_dispatches SET frozen='{"unknown":{"id":"unknown-not-a-known-slot"}}' WHERE task_id='task-render'`)
	s, facts := collectVideo(t, db)
	if s.DatabaseReferencesComplete || len(s.Unresolved) != 5 || s.ArchiveTables["unknown_history"] != 1 {
		t.Fatalf("archive closure: %+v", s)
	}
	for _, f := range facts {
		if f.ID == "unknown-not-a-known-slot" {
			t.Fatal("UUID/name scanning")
		}
	}
	// Selecting facts must never rewrite task states, cancellation or receipts.
	var state string
	var cancelled int
	if db.QueryRow(`SELECT status,cancel_requested FROM video_editor_tasks WHERE id='task-media'`).Scan(&state, &cancelled) != nil || state != "cancelled" || cancelled != 1 {
		t.Fatal("executed/rewrote history")
	}
}
func TestSourceBusinessReaderDeniesForgeryDriftCancellationAndWAL(t *testing.T) {
	for _, name := range []string{"sha", "manifest_sha", "manifest_entry", "wal", "cancel", "late_cancel", "source_replace"} {
		t.Run(name, func(t *testing.T) {
			q, db := sourceFixture(t)
			sourceProjects(t, db)
			q = freezeFixture(t, q, db)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "sha":
				q.Database.SHA256 = strings.Repeat("a", 64)
			case "manifest_sha":
				q.Manifest.SHA256 = strings.Repeat("b", 64)
			case "manifest_entry":
				b, _ := json.Marshal(map[string]any{"files": map[string]any{SourceBusinessPath: map[string]any{"bytes": q.Database.Bytes, "sha256": strings.Repeat("b", 64), "mode": 0400}}, "symlinks": map[string]string{}})
				os.WriteFile(q.Manifest.Path, b, 0600)
				q.Manifest = sourceEvidence(t, q.Manifest.Path)
			case "wal":
				os.WriteFile(q.Database.Path+"-wal", []byte("unfrozen"), 0600)
			case "cancel":
				cancel()
			}
			yields := 0
			s, e := ReadSourceBusiness(ctx, SourceBusinessReader(), q, "owner-a", func(SourceBusinessFact) error {
				yields++
				if name == "late_cancel" {
					cancel()
				}
				if name == "source_replace" {
					replacement := q.Database.Path + ".replacement"
					b, _ := os.ReadFile(q.Database.Path)
					os.WriteFile(replacement, b, 0400)
					if err := os.Rename(replacement, q.Database.Path); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			})
			if e == nil || s.SourceAttested || s.DatabaseReferencesComplete {
				t.Fatal("unverified source marked complete")
			}
			if name != "late_cancel" && name != "source_replace" && yields != 0 {
				t.Fatal("unverified source yielded")
			}
		})
	}
}

type unverifiedReader struct{}

func (unverifiedReader) WithVerifiedDatabase(ctx context.Context, q sourcebusiness.Request, f func(*sql.DB, sourcebusiness.Binding) error) error {
	return f(nil, sourcebusiness.Binding{})
}
func TestSourceBusinessRequiresRealBindingAndPrivateYield(t *testing.T) {
	s, e := ReadSourceBusiness(context.Background(), unverifiedReader{}, sourcebusiness.Request{}, "owner-a", func(SourceBusinessFact) error { t.Fatal("unverified yield"); return nil })
	if !errors.Is(e, ErrSourceBusiness) || s.SourceAttested {
		t.Fatal("forged binding")
	}
}
func TestSourceBusinessConcurrentPublicReadsAreIndependent(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	q = freezeFixture(t, q, db)
	var wg sync.WaitGroup
	for n := 0; n < 4; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := ReadSourceBusiness(context.Background(), SourceBusinessReader(), q, "owner-a", func(SourceBusinessFact) error { return nil })
			if e != nil || !s.SourceAttested {
				t.Errorf("read: %v", e)
			}
		}()
	}
	wg.Wait()
}

type absentReader struct{}

func (absentReader) WithVerifiedDatabase(context.Context, sourcebusiness.Request, func(*sql.DB, sourcebusiness.Binding) error) error {
	return nil
}
func TestSourceBusinessNoCallbackIsNotAttestation(t *testing.T) {
	s, e := ReadSourceBusiness(context.Background(), absentReader{}, sourcebusiness.Request{}, "owner-a", func(SourceBusinessFact) error { return nil })
	if e == nil || s.SourceAttested {
		t.Fatal("empty successful port response became source proof")
	}
}
