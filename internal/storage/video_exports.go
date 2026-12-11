package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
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
