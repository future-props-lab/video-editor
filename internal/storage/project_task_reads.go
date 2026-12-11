package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

func historicalTaskKind(kind string) bool {
	return kind == "clip_merge" || kind == "segment_export" || kind == "asset_bake"
}

// ProjectTaskHistory reads the original application ledger. A historical task
// never becomes a live export claim by appearing in this read model.
func (s *Projects) ProjectTaskHistory(ctx context.Context, owner, projectID, kind string) ([]exporting.Task, error) {
	if !historicalTaskKind(kind) {
		return nil, fault.New(422, "invalid_task_kind", "任务类型无效")
	}
	if _, err := load(ctx, s.db, owner, projectID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind=? ORDER BY created_at DESC,id`, owner, projectID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []exporting.Task{}
	for rows.Next() {
		task, err := scanExportTask(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, task)
	}
	return items, rows.Err()
}

func (s *Projects) ProjectHistoricalTask(ctx context.Context, owner, projectID, kind, id string) (exporting.Task, error) {
	if !historicalTaskKind(kind) {
		return exporting.Task{}, fault.New(422, "invalid_task_kind", "任务类型无效")
	}
	task, err := loadExportTask(ctx, s.db, owner, projectID, id)
	if err != nil {
		return task, err
	}
	if task.Kind != kind {
		return exporting.Task{}, fault.New(404, "not_found", "任务不存在")
	}
	return task, nil
}
