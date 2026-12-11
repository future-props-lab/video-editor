package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
	"io"
	"os"
	"strings"
	"time"
)

type SnapshotImportResult = project.SnapshotImport

func (s Snapshots) Import(ctx context.Context, owner string, input *os.File, fresh func(context.Context) error) (SnapshotImportResult, error) {
	var result SnapshotImportResult
	if err := assetFresh(ctx, fresh); err != nil {
		return result, err
	}
	parsed, err := ParseSnapshot(ctx, input)
	if err != nil {
		return result, err
	}
	if _, err = input.Seek(0, 0); err != nil {
		return result, err
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, snapshotReader{ctx, input}); err != nil {
		return result, err
	}
	sourceSHA := hex.EncodeToString(hash.Sum(nil))
	batch := strings.ReplaceAll(uuid.NewString(), "-", "")
	var existing bool
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		var state string
		e := tx.QueryRowContext(ctx, `SELECT batch_id,state FROM video_import_batches WHERE owner_user_id=? AND source_sha256=? AND state IN ('staging','commit')`, owner, sourceSHA).Scan(&batch, &state)
		if e == nil {
			var native bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_go_snapshot_imports_v1 WHERE owner_user_id=? AND batch_id=? AND source_sha256=?)`, owner, batch, sourceSHA).Scan(&native); e != nil {
				return e
			}
			if !native {
				return fault.New(409, "snapshot_import_unconfirmed", "同一工程包存在历史未决导入，请先核对原回执")
			}
			existing = true
			if state == "staging" {
				return fault.New(409, "snapshot_import_active", "同一工程包正在导入或等待核对")
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		if err := exportWriteOne(ctx, tx, `INSERT INTO video_import_batches(owner_user_id,batch_id,source_sha256,state,updated_at) VALUES(?,?,?,'staging',?)`, owner, batch, sourceSHA, stamp()); err != nil {
			return err
		}
		return exportWriteOne(ctx, tx, `INSERT INTO video_go_snapshot_imports_v1(owner_user_id,batch_id,source_sha256) VALUES(?,?,?)`, owner, batch, sourceSHA)
	})
	if err != nil {
		return result, err
	}
	key := assets.ArchiveKey{BatchID: batch, SourceSHA: sourceSHA}
	if existing {
		return s.deliverSnapshot(ctx, owner, key)
	}
	committed := false
	defer func() {
		if !committed {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			s.abortSnapshot(cleanup, owner, key)
		}
	}()
	manifest := assets.VideoArchiveManifest{ProjectID: uuid.MustParse(batch).String(), Files: []assets.ArchiveFileKey{}}
	descriptors := map[string]SnapshotFile{}
	for _, f := range parsed.Manifest.Assets {
		descriptors[f.SourceID] = f
	}
	mapping := map[string]string{}
	hashes := map[string]string{}
	for ordinal, a := range parsed.Payload.Assets {
		if err = assetFresh(ctx, fresh); err != nil {
			return result, err
		}
		d := descriptors[a.ID]
		staged, err := os.CreateTemp(s.Temporary, "snapshot-stage-")
		if err != nil {
			return result, err
		}
		staged.Chmod(0600)
		copyErr := zipguard.Copy(ctx, parsed.Files[a.ID], staged, d.Bytes)
		if copyErr != nil {
			staged.Close()
			os.Remove(staged.Name())
			return result, copyErr
		}
		if err = staged.Sync(); err != nil {
			staged.Close()
			os.Remove(staged.Name())
			return result, err
		}
		description := assets.SnapshotArchiveDescription{ArchiveDescription: assets.ArchiveDescription{Filename: a.Filename, MIME: a.MIME, Bytes: a.Bytes, SHA: d.SHA}, DisplayName: a.Name}
		record, e := s.Originals.StageVideoArchive(ctx, owner, key, ordinal, description, staged, fresh)
		staged.Close()
		os.Remove(staged.Name())
		if e != nil {
			return result, e
		}
		if record.Kind != a.Kind || record.ByteSize != a.Bytes || record.DisplayName != a.Name {
			return result, snapshotInvalid("工程包素材回执不符")
		}
		mapping[a.ID] = record.ID
		hashes[record.ID] = d.SHA
		fingerprint, _ := description.Fingerprint()
		manifest.Files = append(manifest.Files, assets.ArchiveFileKey{Ordinal: ordinal, DescriptorSHA: fingerprint})
	}
	if _, err = s.Originals.SealVideoArchive(ctx, owner, key, manifest); err != nil {
		return result, err
	}
	manifestSHA, err := manifest.Fingerprint()
	if err != nil {
		return result, err
	}
	doc, err := document.Normalize(parsed.Payload.Timeline)
	if err != nil {
		return result, err
	}
	doc, err = doc.RemapReferences(mapping)
	if err != nil {
		return result, err
	}
	raw, err := doc.JSON()
	if err != nil {
		return result, err
	}
	details := parsed.Payload.Project
	runes := []rune(details.Title)
	suffix := []rune("（副本）")
	if len(runes) > 120-len(suffix) {
		runes = runes[:120-len(suffix)]
	}
	now := stamp()
	result = SnapshotImportResult{Project: project.Project{ID: manifest.ProjectID, Title: string(runes) + string(suffix), Status: details.Status, Created: now, Updated: now, SourceApplication: details.SourceApplication, SourceProject: details.SourceProject, SourceRevision: details.SourceRevision, Compiler: details.Compiler}, Document: raw, Assets: []string{}, Hashes: hashes}
	for _, a := range parsed.Payload.Assets {
		result.Assets = append(result.Assets, mapping[a.ID])
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		return exportWriteOne(ctx, tx, `UPDATE video_import_batches SET state='commit',manifest_sha256=?,result=?,updated_at=? WHERE owner_user_id=? AND batch_id=? AND source_sha256=? AND state='staging'`, manifestSHA, string(encoded), stamp(), owner, batch, sourceSHA)
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if errors.As(err, &unknown) {
			committed = true
		}
		return result, err
	}
	committed = true
	return s.deliverSnapshot(ctx, owner, key)
}
func (s Snapshots) abortSnapshot(ctx context.Context, owner string, key assets.ArchiveKey) error {
	if err := sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE video_import_batches SET state='abort',updated_at=? WHERE owner_user_id=? AND batch_id=? AND source_sha256=? AND state='staging'`, stamp(), owner, key.BatchID, key.SourceSHA)
		return err
	}); err != nil {
		return err
	}
	var state string
	if err := s.Projects.db.QueryRowContext(ctx, `SELECT state FROM video_import_batches WHERE owner_user_id=? AND batch_id=? AND source_sha256=?`, owner, key.BatchID, key.SourceSHA).Scan(&state); err != nil {
		return err
	}
	if state != "abort" {
		return nil
	}
	if _, err := s.Originals.SettleVideoArchive(ctx, owner, key, false, ""); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		return exportWriteOne(ctx, tx, `UPDATE video_import_batches SET state='discarded',updated_at=? WHERE owner_user_id=? AND batch_id=? AND state='abort'`, stamp(), owner, key.BatchID)
	})
}
func (s Snapshots) deliverSnapshot(ctx context.Context, owner string, key assets.ArchiveKey) (SnapshotImportResult, error) {
	var result SnapshotImportResult
	var state, raw string
	var manifest sql.NullString
	if err := s.Projects.db.QueryRowContext(ctx, `SELECT state,result,manifest_sha256 FROM video_import_batches WHERE owner_user_id=? AND batch_id=? AND source_sha256=?`, owner, key.BatchID, key.SourceSHA).Scan(&state, &raw, &manifest); err != nil {
		return result, err
	}
	if state != "commit" && state != "published" || !manifest.Valid || json.Unmarshal([]byte(raw), &result) != nil {
		return result, fault.New(409, "snapshot_import_unconfirmed", "工程包源决议未确认")
	}
	if state == "published" {
		return result, nil
	}
	if _, err := s.Originals.SettleVideoArchive(ctx, owner, key, true, manifest.String); err != nil {
		return result, err
	}
	doc, err := document.Normalize(result.Document)
	if err != nil {
		return result, err
	}
	prepared, err := s.Projects.References.Prepare(ctx, owner, assets.ReferenceChange{RequestID: uuid.NewString(), Kind: "timeline", ResourceID: result.Project.ID, Expected: -1, Assets: doc.ReferenceIDs()})
	if err != nil {
		return result, err
	}
	wrote := false
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, `SELECT state FROM video_import_batches WHERE owner_user_id=? AND batch_id=?`, owner, key.BatchID).Scan(&current); err != nil {
			return err
		}
		if current == "published" {
			return nil
		}
		if current != "commit" {
			return fault.New(409, "snapshot_import_unconfirmed", "工程包源决议已变化")
		}
		p := result.Project
		if err := exportWriteOne(ctx, tx, `INSERT INTO video_editor_projects(id,owner_user_id,title,status,revision,source_application,source_project_id,source_revision,source_compiler_version,created_at,updated_at) VALUES(?,?,?,?,0,?,?,?,?,?,?)`, p.ID, owner, p.Title, p.Status, p.SourceApplication, p.SourceProject, p.SourceRevision, p.Compiler, p.Created, p.Updated); err != nil {
			return err
		}
		if err := exportWriteOne(ctx, tx, `INSERT INTO video_editor_timelines(project_id,document,revision,updated_at) VALUES(?,?,0,?)`, p.ID, string(result.Document), p.Updated); err != nil {
			return err
		}
		for _, id := range result.Assets {
			if err := exportWriteOne(ctx, tx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'queued','{}',?,'{}',0,?,?)`, id, p.ID, result.Hashes[id], p.Created, p.Updated); err != nil {
				return err
			}
		}
		if err := s.Projects.References.Record(ctx, tx, prepared, 0, false); err != nil {
			return err
		}
		if err := exportWriteOne(ctx, tx, `UPDATE video_import_batches SET state='published',updated_at=? WHERE owner_user_id=? AND batch_id=? AND state='commit'`, stamp(), owner, key.BatchID); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			s.Projects.abort(prepared)
		}
		return result, err
	}
	if !wrote {
		s.Projects.abort(prepared)
		return result, nil
	}
	if err = s.Projects.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
		return result, err
	}
	return result, nil
}
func (s Snapshots) Recover(ctx context.Context) error {
	rows, err := s.Projects.db.QueryContext(ctx, `SELECT b.owner_user_id,b.batch_id,b.source_sha256,b.state FROM video_import_batches b JOIN video_go_snapshot_imports_v1 g ON g.owner_user_id=b.owner_user_id AND g.batch_id=b.batch_id AND g.source_sha256=b.source_sha256 WHERE b.state IN ('staging','commit','abort')`)
	if err != nil {
		return err
	}
	type entry struct {
		owner string
		key   assets.ArchiveKey
		state string
	}
	pending := []entry{}
	for rows.Next() {
		var p entry
		if err = rows.Scan(&p.owner, &p.key.BatchID, &p.key.SourceSHA, &p.state); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.state == "commit" {
			_, err = s.deliverSnapshot(ctx, p.owner, p.key)
		} else {
			err = s.abortSnapshot(ctx, p.owner, p.key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
