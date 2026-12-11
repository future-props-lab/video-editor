package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func (h *OwnedProjectMedia) Plan() (projectassets.MediaPlan, error) {
	var plan projectassets.MediaPlan
	if h == nil || h.store == nil {
		return plan, fault.New(403, "media_owner_required", "缺少本次媒体领取")
	}
	err := json.Unmarshal(h.frozen, &plan)
	return plan, err
}

// RejectUnissued delivers a positively unissued cancellation/failure only. It
// verifies full private and original dispatch/task binding before state checks.
func (h *OwnedProjectMedia) RejectUnissued(ctx context.Context, raw []byte) error {
	if h == nil || h.store == nil {
		return fault.New(403, "media_owner_required", "缺少本次媒体领取")
	}
	proof, evidence, err := h.store.readMediaEvidence(raw)
	if err != nil {
		return err
	}
	if proof.nonce != h.nonce || string(proof.frozen) != string(h.frozen) || (evidence.Observation.Status != "failed" && evidence.Observation.Status != "cancelled") || len(evidence.Observation.Result.Variants) > 0 || evidence.Observation.Artifact != nil {
		return fault.New(409, "media_binding_conflict", "未发出媒体处理的回执不符")
	}
	record, err := mediaObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	return mediaObservedTransaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "reserved", evidence.Observation.Status); err != nil {
			return err
		}
		var phase string
		var stored sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_media_attempts_v1 WHERE task_id=?`, h.plan.ID).Scan(&phase, &stored); err != nil {
			return err
		}
		if phase == evidence.Observation.Status {
			if stored.Valid && stored.String == record {
				return nil
			}
			return fault.New(409, "media_observation_conflict", "未开始结果已确认其他事实")
		}
		task, err := loadExportTask(ctx, tx, h.plan.Owner, h.plan.Project, h.plan.ID)
		if err != nil {
			return err
		}
		if task.Status != "queued" || task.Progress != 0 || task.OutputAssetID != nil || task.Error != nil {
			return fault.New(409, "media_binding_conflict", "素材任务无法确认为未开始")
		}
		problem := evidence.Observation.Problem
		if problem == "" {
			problem = "素材处理未开始，原件已保留"
		}
		now := stamp()
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status=?,error=?,revision=revision+1,finished_at=?,updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status='queued' AND revision=?`, evidence.Observation.Status, problem, now, now, h.plan.ID, h.plan.Owner, h.plan.Project, task.Revision); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status='failed',error=?,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND processing_status='queued'`, problem, now, h.plan.Descriptor.AssetID, h.plan.Project); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_media_attempts_v1 SET phase=?,observation=?,updated_at=? WHERE task_id=? AND phase='reserved'`, evidence.Observation.Status, record, now, h.plan.ID)
	})
}
