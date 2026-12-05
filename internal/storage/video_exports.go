package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/google/uuid"
)

type exportQuery interface {
	query
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func exportSnapshot(ctx context.Context, q exportQuery, owner, id string) (string, exporting.Snapshot, error) {
	p, err := load(ctx, q, owner, id)
	if err != nil {
		return "", exporting.Snapshot{}, err
	}
	timeline, err := timelineSnapshot(ctx, q, owner, id)
	if err != nil {
		return "", exporting.Snapshot{}, err
	}
	doc, err := document.Normalize(timeline.Document)
	if err != nil {
		return "", exporting.Snapshot{}, err
	}
	result := exporting.Snapshot{Document: append(json.RawMessage{}, timeline.Document...), Revision: timeline.Revision, Assets: []exporting.AssetFact{}}
	ids := doc.AssetIDs()
	if len(ids) == 0 {
		return p.Title, result, nil
	}
	if len(ids) > 10000 {
		return "", result, fault.New(413, "render_snapshot_too_large", "导出素材范围过大")
	}
	marks := make([]string, len(ids))
	args := []any{id}
	for i, asset := range ids {
		marks[i] = "?"
		args = append(args, asset)
	}
	rows, err := q.QueryContext(ctx, `SELECT asset_id,fingerprint,revision,processing_status FROM video_editor_asset_metadata WHERE project_id=? AND asset_id IN (`+strings.Join(marks, ",")+") ORDER BY asset_id", args...)
	if err != nil {
		return "", result, err
	}
	defer rows.Close()
	for rows.Next() {
		var fact exporting.AssetFact
		var fingerprint sql.NullString
		if err := rows.Scan(&fact.ID, &fingerprint, &fact.Revision, &fact.Processing); err != nil {
			return "", result, err
		}
		fact.Fingerprint = fingerprint.String
		fact.FingerprintMissing = !fingerprint.Valid
		result.Assets = append(result.Assets, fact)
	}
	return p.Title, result, rows.Err()
}
func (s *Projects) ExportPreview(ctx context.Context, owner, id string, input exporting.PreviewInput) (exporting.Preview, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return exporting.Preview{}, err
	}
	defer tx.Rollback()
	_, snapshot, err := exportSnapshot(ctx, tx, owner, id)
	if err != nil {
		return exporting.Preview{}, err
	}
	result, err := exporting.Preflight(snapshot, input)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// ExportTask keeps compatibility for provider storage consumers; the public
// read model is declared independently of this adapter.
type ExportTask = exporting.Task

const exportTaskColumns = `id,project_id,request_id,kind,status,progress,output_asset_id,error,result_detail,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT)`

func scanExportTask(row scanner) (ExportTask, error) {
	var result ExportTask
	var output, problem sql.NullString
	var detail string
	err := row.Scan(&result.ID, &result.ProjectID, &result.RequestID, &result.Kind, &result.Status, &result.Progress, &output, &problem, &detail, &result.Revision, &result.Created, &result.Updated)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "渲染任务不存在")
	}
	if err != nil {
		return result, err
	}
	var details map[string]json.RawMessage
	if json.Unmarshal([]byte(detail), &details) != nil || !slices.Contains([]string{"queued", "running", "completed", "failed", "cancelled"}, result.Status) || !slices.Contains([]string{"media", "render", "segment_export", "asset_bake", "clip_merge", "preview_render"}, result.Kind) || result.Progress < 0 || result.Progress > 100 {
		return result, fault.New(409, "render_receipt_invalid", "原成片任务结果内容无效，请保留后核对")
	}
	if details == nil {
		detail = "{}"
	}
	result.Detail = json.RawMessage(detail)
	if output.Valid {
		value := output.String
		result.OutputAssetID = &value
	}
	if problem.Valid {
		value := problem.String
		result.Error = &value
	}
	result.Created = timestamp(result.Created)
	result.Updated = timestamp(result.Updated)
	return result, nil
}
func loadExportTask(ctx context.Context, q query, owner, projectID, id string) (ExportTask, error) {
	if _, err := load(ctx, q, owner, projectID); err != nil {
		return ExportTask{}, err
	}
	return scanExportTask(q.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND id=?`, owner, projectID, id))
}
func (s *Projects) ExportTask(ctx context.Context, owner, projectID, id string) (ExportTask, error) {
	return loadExportTask(ctx, s.db, owner, projectID, id)
}
func (s *Projects) ExportTasks(ctx context.Context, owner, projectID string) ([]ExportTask, error) {
	if _, err := load(ctx, s.db, owner, projectID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind='render' ORDER BY created_at DESC,id`, owner, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ExportTask{}
	for rows.Next() {
		task, err := scanExportTask(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, task)
	}
	return result, rows.Err()
}
func exportWriteOne(ctx context.Context, tx *sql.Tx, statement string, args ...any) error {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(503, "render_write_unconfirmed", "成片任务或回执写入未确认")
	}
	return nil
}

// AdmitExport preserves the source request-ID replay behavior. Only a newly
// committed admission returns a live handle. Existing/imported/unknown rows are
// readable, but neither a request-ID replay nor restart recreates execution.
func (s *Projects) AdmitExport(ctx context.Context, owner, projectID string, input exporting.CreateInput, fresh func(context.Context) error) (ExportTask, *OwnedVideoExport, error) {
	if err := input.Validate(); err != nil {
		return ExportTask{}, nil, err
	}
	if fresh == nil {
		return ExportTask{}, nil, fault.New(403, "forbidden", "需要当前账号的导出授权")
	}
	if err := fresh(ctx); err != nil {
		return ExportTask{}, nil, err
	}
	if _, err := load(ctx, s.db, owner, projectID); err != nil {
		return ExportTask{}, nil, err
	}
	if prior, err := scanExportTask(s.db.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, projectID, input.RequestID)); err == nil {
		return prior, nil, nil
	} else {
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 404 {
			return ExportTask{}, nil, err
		}
	}

	identity := uuid.NewString()
	var result ExportTask
	var frozen, liveSnapshot, livePayload []byte
	created := false
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := load(ctx, tx, owner, projectID); err != nil {
			return err
		}
		prior, err := scanExportTask(tx.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, projectID, input.RequestID))
		if err == nil {
			result = prior
			return nil
		}
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 404 {
			return err
		}
		title, snapshot, err := exportSnapshot(ctx, tx, owner, projectID)
		if err != nil {
			return err
		}
		preview, err := exporting.Preflight(snapshot, input.PreviewInput)
		if err != nil {
			return err
		}
		if !preview.Ready {
			return fault.New(422, "render_not_ready", "渲染预检未通过")
		}
		if preview.Fingerprint != input.Fingerprint {
			return fault.New(422, "preview_stale", "预检结果已过期")
		}
		filename := strings.Map(func(char rune) rune {
			if char < 32 {
				return -1
			}
			return char
		}, strings.ReplaceAll(title, `\`, "/"))
		filename = filepath.Base(filename + "-" + identity[:8] + ".mp4")
		end := int64(input.StartUS) + preview.DurationUS
		files := make([]exporting.Input, 0, len(snapshot.Assets))
		for _, row := range snapshot.Assets {
			files = append(files, exporting.Input{ID: row.ID, SHA256: row.Fingerprint})
		}
		slices.SortFunc(files, func(a, b exporting.Input) int { return strings.Compare(a.ID, b.ID) })
		request := exporting.Request{Document: snapshot.Document, Preset: input.Preset, StartUS: int64(input.StartUS), EndUS: end, Filename: filename, Files: files}
		frozen, err = request.Bytes()
		if err != nil {
			return fault.New(422, "render_not_ready", "素材摘要或成片范围不符合要求")
		}
		payload, err := json.Marshal(input)
		if err != nil {
			return err
		}
		detail, err := json.Marshal(map[string]any{"durationUs": preview.DurationUS, "frameCount": preview.Frames, "preset": input.Preset, "fingerprint": preview.Fingerprint})
		if err != nil {
			return err
		}
		liveSnapshot = append([]byte{}, snapshot.Document...)
		livePayload = append([]byte{}, payload...)
		now := stamp()
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,cancel_requested,revision,created_at,updated_at) VALUES(?,?,?,?,'render','queued',0,?,?,?,0,0,?,?)`, identity, owner, projectID, input.RequestID, string(payload), string(snapshot.Document), string(detail), now, now); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_render_dispatches(task_id,owner_user_id,project_id,frozen,settled,checked_at) VALUES(?,?,?,?,0,?)`, identity, owner, projectID, string(frozen), now); err != nil {
			return err
		}
		result, err = loadExportTask(ctx, tx, owner, projectID, identity)
		if err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return ExportTask{}, nil, err
	}
	if !created {
		return result, nil, nil
	}
	return result, &OwnedVideoExport{store: s, owner: owner, project: projectID, task: result.ID, frozen: append([]byte{}, frozen...), snapshot: liveSnapshot, payload: livePayload}, nil
}
