package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

func (s *VideoExportStore) PrepareOutputMedia(ctx context.Context, owner, project, task string, published exporting.PublishedFile, output exporting.Output, check func(context.Context) error) error {
	if err := assetFresh(ctx, check); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := availableProject(ctx, tx, owner, project); err != nil {
			return err
		}
		current, err := loadExportTask(ctx, tx, owner, project, task)
		if err != nil {
			return err
		}
		if current.Status != "running" {
			return fault.New(409, "render_binding_conflict", "输出媒体准备需要本次活动任务")
		}
		return prepareOutputMedia(ctx, tx, project, published, output)
	})
}
func prepareOutputMedia(ctx context.Context, q exportQuery, project string, published exporting.PublishedFile, output exporting.Output) error {
	var id, sha string
	err := q.QueryRowContext(ctx, `SELECT project_id,fingerprint FROM video_editor_asset_metadata WHERE asset_id=?`, published.ID).Scan(&id, &sha)
	if err == nil {
		if id != project || sha != output.SHA256 {
			return fault.New(409, "render_output_metadata_conflict", "输出素材范围不符")
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	tx, ok := q.(*sql.Tx)
	if !ok {
		return fault.New(503, "render_write_unconfirmed", "输出准备需要来源事务")
	}
	return exportWriteOne(ctx, tx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'queued',?,?,'{}',0,?,?)`, published.ID, project, string(output.Probe), output.SHA256, stamp(), stamp())
}
func (s *VideoExportStore) OutputMediaReady(ctx context.Context, project, asset string) (bool, error) {
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT processing_status FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, project, asset).Scan(&state)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if state == "failed" || state == "cancelled" {
		return false, fault.New(409, "render_media_pending", "原件已发布，媒体准备未完成；请核对已有素材任务")
	}
	return state == "ready", nil
}
