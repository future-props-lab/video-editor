package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
)

func (s *Projects) CommitTimeline(ctx context.Context, owner, id string, batch document.Batch, candidate document.Document, fresh func(context.Context) error) (project.Timeline, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return project.Timeline{}, err
	}
	// Read the revision before the receipt: observing a new revision must also
	// observe the receipt committed with it. The reverse order can report a
	// stale-version conflict for an identical request that just finished.
	current, err := s.Timeline(ctx, owner, id)
	if err != nil {
		return project.Timeline{}, err
	}
	if replay, err := s.ReplayTimeline(ctx, owner, id, batch); err != nil {
		return project.Timeline{}, err
	} else if replay {
		return s.Timeline(ctx, owner, id)
	}
	if batch.Expected < 0 || batch.Expected == math.MaxInt64 {
		return project.Timeline{}, fault.New(422, "validation_error", "时间线版本超出可写范围")
	}
	if current.Revision != batch.Expected {
		return project.Timeline{}, fault.Revision(batch.Expected, current.Revision, current)
	}
	if s.References == nil {
		return project.Timeline{}, fault.New(503, "retention_unavailable", "素材引用协调器尚未连接")
	}
	raw, err := candidate.JSON()
	if err != nil {
		return project.Timeline{}, err
	}
	ops, err := batch.OperationsJSON()
	if err != nil {
		return project.Timeline{}, err
	}
	ids := candidate.ReferenceIDs()
	prepared, err := s.References.PrepareNew(ctx, owner, assets.ReferenceChange{Kind: "timeline", ResourceID: id, Expected: batch.Expected, Assets: ids})
	if err != nil {
		latest, readErr := s.Timeline(ctx, owner, id)
		if replay, replayErr := s.ReplayTimeline(ctx, owner, id, batch); replay || replayErr != nil {
			if replayErr != nil {
				return project.Timeline{}, replayErr
			}
			return s.Timeline(ctx, owner, id)
		}
		if readErr == nil && latest.Revision != batch.Expected {
			return project.Timeline{}, fault.Revision(batch.Expected, latest.Revision, latest)
		}
		return project.Timeline{}, err
	}
	if err := fresh(ctx); err != nil {
		s.References.AbortUnused(prepared)
		return project.Timeline{}, err
	}
	wrote := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := availableProject(ctx, tx, owner, id); err != nil {
			return err
		}
		current, err := timelineSnapshot(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if replay, err := replayTimeline(ctx, tx, owner, id, batch); replay || err != nil {
			return err
		}
		if current.Revision != batch.Expected {
			return fault.Revision(batch.Expected, current.Revision, current)
		}
		for _, op := range batch.Operations {
			if op["type"] == "applyClipMerge" || op["type"] == "undoClipMerge" {
				contexts, e := mergeContexts(ctx, tx, owner, id, batch)
				if e != nil {
					return e
				}
				source, e := document.Normalize(current.Document)
				if e != nil {
					return e
				}
				rechecked, e := source.ApplyWithMerges(batch, contexts)
				if e != nil {
					return e
				}
				actual, e := rechecked.JSON()
				if e != nil {
					return e
				}
				if string(actual) != string(raw) {
					return fault.New(409, "merge_source_changed", "合并上下文已变化")
				}
				break
			}
		}
		if err := checkTimelineMedia(ctx, tx, id, ids); err != nil {
			return err
		}
		now := stamp()
		changed, err := tx.ExecContext(ctx, `UPDATE video_editor_timelines SET document=?,revision=?,updated_at=? WHERE project_id=? AND revision=?`, string(raw), batch.Expected+1, now, id, batch.Expected)
		if err != nil {
			return err
		}
		n, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "revision_conflict", "时间线已更新")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO video_editor_operation_batches(id,owner_user_id,project_id,request_id,base_revision,result_revision,operations,created_at) VALUES(?,?,?,?,?,?,?,?)`, uuid.NewString(), owner, id, batch.Request, batch.Expected, batch.Expected+1, string(ops), now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE video_editor_projects SET updated_at=? WHERE owner_user_id=? AND id=?`, now, owner, id); err != nil {
			return err
		}
		if err := s.References.Record(ctx, tx, prepared, batch.Expected+1, false); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			s.References.AbortUnused(prepared)
		}
		return project.Timeline{}, err
	}
	if !wrote {
		s.References.AbortUnused(prepared)
		return s.Timeline(ctx, owner, id)
	}
	if err := s.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
		return project.Timeline{}, fault.New(503, "retention_unconfirmed", "时间线已保存，素材引用仍待核对；请读取原请求")
	}
	return s.Timeline(ctx, owner, id)
}
