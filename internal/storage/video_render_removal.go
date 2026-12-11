package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// checkRenderRemoval is repeated under the same transaction as metadata,
// dispatch removal and the provider's original-file deletion marker.
func checkRenderRemoval(ctx context.Context, q query, owner, project, id string, expected int64) (ExportTask, error) {
	task, err := loadExportTask(ctx, q, owner, project, id)
	if err != nil {
		return task, err
	}
	if task.Kind != "render" {
		return task, fault.New(404, "not_found", "成片导出任务不存在")
	}
	if task.Status != "completed" && task.Status != "failed" && task.Status != "cancelled" {
		return task, fault.New(409, "task_active", "进行中的导出任务不能删除")
	}
	if task.Revision != expected {
		return task, fault.Revision(expected, task.Revision, task)
	}
	var n int
	if err = q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM video_go_export_attempts_v1 WHERE task_id=? AND phase<>'settled')+(SELECT count(*) FROM video_render_dispatches WHERE task_id=? AND settled=0)`, id, id).Scan(&n); err != nil {
		return task, err
	}
	if n > 0 {
		return task, fault.New(409, "render_outcome_unknown", "成片交付未确认，保留任务及原件")
	}
	return task, nil
}
func removeRenderTask(ctx context.Context, tx *sql.Tx, owner, project, id string, expected int64, output *string) error {
	task, err := checkRenderRemoval(ctx, tx, owner, project, id, expected)
	if err != nil {
		return err
	}
	// Asset removal clears output references before this callback. The original
	// output was checked before preparation and is bound by the file marker.
	if task.OutputAssetID != nil && (output == nil || *task.OutputAssetID != *output) {
		return fault.New(409, "revision_conflict", "成片原件已变化")
	}
	var binding, nonce, observation string
	e := tx.QueryRowContext(ctx, `SELECT binding_sha256,nonce_sha256,observation FROM video_go_export_attempts_v1 WHERE task_id=? AND phase='settled'`, id).Scan(&binding, &nonce, &observation)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if e == nil {
		var receipt struct {
			Hash string `json:"receipt_sha256"`
		}
		if json.Unmarshal([]byte(observation), &receipt) != nil || len(receipt.Hash) != 64 {
			return fault.New(409, "render_outcome_unknown", "成片私有回执未确认")
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_go_export_removals_v1(task_id,owner_user_id,project_id,binding_sha256,nonce_sha256,receipt_sha256,removed_at) VALUES(?,?,?,?,?,?,?)`, id, owner, project, binding, nonce, receipt.Hash, stamp()); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM video_render_dispatches WHERE task_id=? AND owner_user_id=? AND project_id=? AND settled=1`, id, owner, project); err != nil {
		return err
	}
	return exportWriteOne(ctx, tx, `DELETE FROM video_editor_tasks WHERE id=? AND owner_user_id=? AND project_id=? AND revision=?`, id, owner, project, expected)
}
func (s ProjectAssetChanges) RemoveRender(ctx context.Context, owner, project, id string, expected int64, fresh func(context.Context) error) error {
	if err := assetFresh(ctx, fresh); err != nil {
		return err
	}
	task, err := checkRenderRemoval(ctx, s.Projects.db, owner, project, id, expected)
	if err != nil {
		return err
	}
	if task.OutputAssetID != nil {
		if s.Originals == nil {
			return fault.New(503, "asset_changes_unavailable", "素材变更端口未连接")
		}
		_, err = s.Originals.Describe(ctx, owner, *task.OutputAssetID)
		if err == nil {
			return s.removeAsset(ctx, owner, project, *task.OutputAssetID, &id, expected, fresh)
		}
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 404 || problem.Code != "not_found" {
			return err
		}
		// The task can outlive its deleted output. Remove only the stale task,
		// preserving project edits, source assets and publication evidence.
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		current, err := checkRenderRemoval(ctx, tx, owner, project, id, expected)
		if err != nil {
			return err
		}
		if (current.OutputAssetID == nil) != (task.OutputAssetID == nil) || current.OutputAssetID != nil && *current.OutputAssetID != *task.OutputAssetID {
			return fault.New(409, "revision_conflict", "成片原件已变化")
		}
		if current.OutputAssetID != nil {
			if _, err := s.Originals.Describe(ctx, owner, *current.OutputAssetID); err == nil {
				return fault.New(409, "revision_conflict", "成片原件已变化")
			} else {
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Status != 404 || problem.Code != "not_found" {
					return err
				}
			}
		}
		return removeRenderTask(ctx, tx, owner, project, id, expected, current.OutputAssetID)
	})
}
