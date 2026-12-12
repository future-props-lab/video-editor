package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/google/uuid"
)

func assetRemovalGuard(ctx context.Context, q mediaActivityQuery, owner, projectID, asset string) error {
	blockers, err := mediaActivity(ctx, q, owner, projectID, asset)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return fault.New(409, "asset_in_use", "素材处理仍在运行或结果未知，原件与证据已保留")
	}
	checks := []struct {
		SQL  string
		Args []any
	}{
		{`SELECT count(*) FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind<>'media' AND status NOT IN ('completed','failed','cancelled')`, []any{owner, projectID}},
		{`SELECT count(*) FROM video_go_export_attempts_v1 WHERE owner_user_id=? AND project_id=? AND phase<>'settled'`, []any{owner, projectID}},
		{`SELECT count(*) FROM video_render_dispatches WHERE owner_user_id=? AND project_id=? AND settled=0`, []any{owner, projectID}},
		{`SELECT count(*) FROM video_asset_intakes WHERE owner_user_id=? AND project_id=? AND state NOT IN ('settled','rejected')`, []any{owner, projectID}},
		{`SELECT count(*) FROM video_media_dispatches d LEFT JOIN video_editor_tasks t ON t.id=d.task_id WHERE d.owner_user_id=? AND d.project_id=? AND d.asset_id=? AND d.historical=0 AND (t.id IS NULL OR t.owner_user_id<>d.owner_user_id OR t.project_id<>d.project_id OR t.status NOT IN ('completed','failed','cancelled'))`, []any{owner, projectID, asset}},
		{`SELECT count(*) FROM video_motion_handoffs WHERE owner_user_id=? AND project_id=? AND state NOT IN ('completed','failed')`, []any{owner, projectID}},
		{`SELECT count(*) FROM video_segment_deliveries WHERE owner_user_id=? AND project_id=? AND state NOT IN ('published','aborted')`, []any{owner, projectID}},
	}
	for _, check := range checks {
		var n int
		if err = q.QueryRowContext(ctx, check.SQL, check.Args...).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fault.New(409, "asset_in_use", "项目存在活动或未确认的原件交付，暂不可删除")
		}
	}
	var raw string
	err = q.QueryRowContext(ctx, `SELECT document FROM video_editor_timelines WHERE project_id=?`, projectID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, _, err = projectassets.RemoveAssetPlacement([]byte(raw), asset)
	return err
}
func (s ProjectAssetChanges) RemoveAsset(ctx context.Context, owner, projectID, asset string, fresh func(context.Context) error) error {
	return s.removeAsset(ctx, owner, projectID, asset, nil, 0, fresh)
}
func (s ProjectAssetChanges) removeAsset(ctx context.Context, owner, projectID, asset string, renderID *string, expected int64, fresh func(context.Context) error) error {
	if err := assetFresh(ctx, fresh); err != nil {
		return err
	}
	if _, err := s.original(ctx, owner, projectID, asset); err != nil {
		return err
	}
	_, revision, err := assetMetadata(ctx, s.Projects.db, projectID, asset)
	if err != nil {
		return err
	}
	if revision == math.MaxInt64 {
		return fault.New(422, "invalid_resource_revision", "素材修订超出可写范围")
	}
	if err = assetRemovalGuard(ctx, s.Projects.db, owner, projectID, asset); err != nil {
		return err
	}
	change, err := project.FileMutationChange(uuid.NewString(), asset, revision, project.FileMutation{Project: projectID, RenderID: renderID})
	if err != nil {
		return err
	}
	prepared, err := s.prepare(ctx, owner, change)
	if err != nil {
		return err
	}
	if err = assetFresh(ctx, fresh); err != nil {
		s.Projects.References.AbortUnused(prepared)
		return err
	}
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		if renderID != nil {
			task, e := checkRenderRemoval(ctx, tx, owner, projectID, *renderID, expected)
			if e != nil {
				return e
			}
			if task.OutputAssetID == nil || *task.OutputAssetID != asset {
				return fault.New(409, "revision_conflict", "成片原件已变化")
			}
		}
		if _, err := load(ctx, tx, owner, projectID); err != nil {
			return err
		}
		_, current, err := assetMetadata(ctx, tx, projectID, asset)
		if err != nil {
			return err
		}
		if current != revision {
			return fault.New(409, "revision_conflict", "素材状态已更新，请重试删除")
		}
		if err = assetRemovalGuard(ctx, tx, owner, projectID, asset); err != nil {
			return err
		}
		var raw string
		var timelineRevision int64
		err = tx.QueryRowContext(ctx, `SELECT document,revision FROM video_editor_timelines WHERE project_id=?`, projectID).Scan(&raw, &timelineRevision)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			updated, changed, err := projectassets.RemoveAssetPlacement([]byte(raw), asset)
			if err != nil {
				return err
			}
			if changed {
				if timelineRevision == math.MaxInt64 {
					return fault.New(422, "invalid_resource_revision", "时间轴修订超出可写范围")
				}
				if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_timelines SET document=?,revision=revision+1,updated_at=? WHERE project_id=? AND revision=?`, string(updated), stamp(), projectID, timelineRevision); err != nil {
					return err
				}
			}
		}
		var expectedOutputs int64
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND output_asset_id=?`, owner, projectID, asset).Scan(&expectedOutputs); err != nil {
			return err
		}
		changedOutputs, err := tx.ExecContext(ctx, `UPDATE video_editor_tasks SET output_asset_id=NULL WHERE owner_user_id=? AND project_id=? AND output_asset_id=?`, owner, projectID, asset)
		if err != nil {
			return err
		}
		affected, err := changedOutputs.RowsAffected()
		if err != nil {
			return err
		}
		if affected != expectedOutputs {
			return fault.New(503, "asset_write_unconfirmed", "素材输出引用变更未确认")
		}
		if err = projectAssetWriteOne(ctx, tx, `DELETE FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=? AND revision=?`, asset, projectID, revision); err != nil {
			return err
		}
		if renderID != nil {
			if err = removeRenderTask(ctx, tx, owner, projectID, *renderID, expected, &asset); err != nil {
				return err
			}
		}
		return s.Projects.References.Record(ctx, tx, prepared, revision+1, true)
	})
	if err != nil {
		var uncertain *sqlite.CommitError
		if !errors.As(err, &uncertain) {
			s.Projects.References.AbortUnused(prepared)
		}
		return assetChangeResult(err)
	}
	if err = s.Projects.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
		return fault.New(503, "asset_change_unconfirmed", "素材删除已保存，原件回执仍待确认")
	}
	return nil
}
