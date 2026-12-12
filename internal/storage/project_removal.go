package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/project"
	"math"
)

// Older creation receipts can outlive project removal.
func projectRemoved(ctx context.Context, q operations.Query, owner, id string) (bool, error) {
	var removed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_go_project_removals_v1 WHERE owner_user_id=? AND project_id=?)`, owner, id).Scan(&removed)
	return removed, err
}

func availableProject(ctx context.Context, q query, owner, id string) (project.Project, error) {
	removed, err := projectRemoved(ctx, q, owner, id)
	if err != nil {
		return project.Project{}, err
	}
	if removed {
		return project.Project{}, fault.New(404, "not_found", "剪辑项目不存在")
	}
	return load(ctx, q, owner, id)
}
func projectRemovalGuard(ctx context.Context, q query, owner, id string) error {
	for _, sql := range []string{
		`SELECT count(*) FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND status NOT IN ('completed','failed','cancelled')`,
		`SELECT count(*) FROM video_go_export_attempts_v1 WHERE owner_user_id=? AND project_id=? AND phase<>'settled'`,
		`SELECT count(*) FROM video_asset_intakes WHERE owner_user_id=? AND project_id=? AND state NOT IN ('settled','rejected')`,
		`SELECT count(*) FROM video_go_media_attempts_v1 n JOIN video_editor_tasks t ON t.id=n.task_id WHERE t.owner_user_id=? AND t.project_id=? AND n.phase NOT IN ('completed','failed','cancelled')`,
		`SELECT count(*) FROM video_render_dispatches WHERE owner_user_id=? AND project_id=? AND settled=0`,
		`SELECT count(*) FROM video_motion_handoffs WHERE owner_user_id=? AND project_id=? AND state NOT IN ('completed','failed')`,
		`SELECT count(*) FROM video_segment_deliveries WHERE owner_user_id=? AND project_id=? AND state NOT IN ('published','aborted')`,
	} {
		var count int
		if err := q.QueryRowContext(ctx, sql, owner, id).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return fault.New(409, "project_tasks_unconfirmed", "项目仍有活动或未知任务，原项目与证据已保留")
		}
	}
	return nil
}

type ProjectRemovals struct {
	Projects  *Projects
	Originals *assets.Store
}

func (s ProjectRemovals) RemoveProject(ctx context.Context, owner, id string, expected int64, fresh func(context.Context) error) error {
	if err := assetFresh(ctx, fresh); err != nil {
		return err
	}
	p, err := availableProject(ctx, s.Projects.db, owner, id)
	if err != nil {
		return err
	}
	if expected < 0 || expected == math.MaxInt64 {
		return fault.New(422, "validation_error", "项目修订超出范围")
	}
	if p.Revision != expected {
		return fault.Revision(expected, p.Revision, p)
	}
	if err = projectRemovalGuard(ctx, s.Projects.db, owner, id); err != nil {
		return err
	}
	if err = s.Originals.CheckVideoProjectRemoval(ctx, owner, id); err != nil {
		return err
	}
	timeline, err := s.Projects.TimelineSnapshot(ctx, owner, id)
	if err != nil {
		return err
	}
	if timeline.Revision == math.MaxInt64 {
		return fault.New(422, "validation_error", "时间线修订超出范围")
	}
	primary, err := s.Projects.References.PrepareNew(ctx, owner, assets.ReferenceChange{Kind: "project", ResourceID: id, Expected: expected, Assets: []string{}})
	if err != nil {
		return err
	}
	pins, err := s.Projects.References.PrepareNew(ctx, owner, assets.ReferenceChange{Kind: "timeline", ResourceID: id, Expected: timeline.Revision, Assets: []string{}})
	if err != nil {
		s.Projects.References.AbortUnused(primary)
		return err
	}
	abort := func() { s.Projects.References.AbortUnused(primary, pins) }
	if err = assetFresh(ctx, fresh); err != nil {
		abort()
		return err
	}
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		current, err := availableProject(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return fault.Revision(expected, current.Revision, current)
		}
		latest, err := timelineSnapshot(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if latest.Revision != timeline.Revision {
			return fault.Revision(timeline.Revision, latest.Revision, latest)
		}
		if err = projectRemovalGuard(ctx, tx, owner, id); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_go_project_removals_v1(owner_user_id,project_id,project_revision,timeline_revision,project_request,timeline_request,phase,removed_at) VALUES(?,?,?,?,?,?,'committed',?)`, owner, id, expected+1, timeline.Revision+1, primary.RequestID, pins.RequestID, stamp()); err != nil {
			return err
		}
		if err = operations.EraseResource(ctx, tx, owner, "video-project-create", id, ""); err != nil {
			return err
		}
		if err = s.Projects.References.Record(ctx, tx, primary, expected+1, true); err != nil {
			return err
		}
		return s.Projects.References.Record(ctx, tx, pins, timeline.Revision+1, true)
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			abort()
		}
		return err
	}
	return s.finalize(ctx, owner, id)
}
func (s ProjectRemovals) finalize(ctx context.Context, owner, id string) error {
	var p, t int64
	var pr, tr, phase string
	if err := s.Projects.db.QueryRowContext(ctx, `SELECT project_revision,timeline_revision,project_request,timeline_request,phase FROM video_go_project_removals_v1 WHERE owner_user_id=? AND project_id=?`, owner, id).Scan(&p, &t, &pr, &tr, &phase); err != nil {
		return err
	}
	if phase == "completed" {
		return nil
	}
	for _, request := range []string{pr, tr} {
		if err := s.Projects.References.Deliver(ctx, owner, request); err != nil {
			return err
		}
	}
	if err := s.Originals.FinalizeVideoProjectRemoval(ctx, owner, id, p, t); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		return exportWriteOne(ctx, tx, `UPDATE video_go_project_removals_v1 SET phase='completed' WHERE owner_user_id=? AND project_id=? AND phase='committed'`, owner, id)
	})
}
func (s ProjectRemovals) Recover(ctx context.Context) error {
	rows, err := s.Projects.db.QueryContext(ctx, `SELECT owner_user_id,project_id FROM video_go_project_removals_v1 WHERE phase='committed'`)
	if err != nil {
		return err
	}
	pending := [][2]string{}
	for rows.Next() {
		var p [2]string
		if err = rows.Scan(&p[0], &p[1]); err != nil {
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
		if err = s.finalize(ctx, p[0], p[1]); err != nil {
			return err
		}
	}
	return nil
}
