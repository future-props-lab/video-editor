package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type OwnedProjectMedia struct {
	store  *ProjectAssetIntakes
	plan   projectassets.MediaPlan
	nonce  string
	frozen []byte
	mu     sync.Mutex
	issued bool
}

func (*OwnedProjectMedia) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("live project media handle is private")
}
func (h *OwnedProjectMedia) check(ctx context.Context, q query, allowed ...string) error {
	if h == nil || h.store == nil || len(h.nonce) != 64 {
		return fault.New(403, "media_owner_required", "缺少本次素材处理执行权")
	}
	var phase, nonce, binding, frozen, owner, project, asset, kind, payload, snapshot string
	var historical bool
	err := q.QueryRowContext(ctx, `SELECT n.phase,n.nonce_sha256,n.binding_sha256,n.frozen,d.owner_user_id,d.project_id,d.asset_id,d.historical,t.kind,t.request_payload,t.snapshot_document FROM video_go_media_attempts_v1 n JOIN video_media_dispatches d ON d.task_id=n.task_id JOIN video_editor_tasks t ON t.id=n.task_id AND t.owner_user_id=d.owner_user_id AND t.project_id=d.project_id WHERE n.task_id=?`, h.plan.ID).Scan(&phase, &nonce, &binding, &frozen, &owner, &project, &asset, &historical, &kind, &payload, &snapshot)
	if err != nil {
		return err
	}
	expectedPayload, _ := json.Marshal(map[string]string{"assetId": h.plan.Descriptor.AssetID})
	if nonce != assetIntakeHash([]byte(h.nonce)) || binding != assetIntakeHash(h.frozen) || frozen != string(h.frozen) || owner != h.plan.Owner || project != h.plan.Project || asset != h.plan.Descriptor.AssetID || historical || kind != "media" || payload != string(expectedPayload) || snapshot != "{}" {
		return fault.New(409, "media_binding_conflict", "素材任务、分发或私有领取与冻结范围不符")
	}
	for _, candidate := range allowed {
		if phase == candidate {
			return nil
		}
	}
	return fault.New(409, "media_phase_conflict", "素材处理阶段已变化")
}
func (h *OwnedProjectMedia) Issue(ctx context.Context, fresh func(context.Context) error) (projectassets.MediaPlan, error) {
	if h == nil || h.store == nil || fresh == nil {
		return projectassets.MediaPlan{}, fault.New(403, "media_owner_required", "需要本次素材处理当前授权")
	}
	if err := fresh(ctx); err != nil {
		return projectassets.MediaPlan{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.issued {
		return projectassets.MediaPlan{}, fault.New(409, "media_already_issued", "素材处理已领取或结果未确认")
	}
	h.issued = true
	err := sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "reserved"); err != nil {
			return err
		}
		task, err := loadExportTask(ctx, tx, h.plan.Owner, h.plan.Project, h.plan.ID)
		if err != nil {
			return err
		}
		var cancelled bool
		if err = tx.QueryRowContext(ctx, `SELECT cancel_requested FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&cancelled); err != nil {
			return err
		}
		if task.Progress != 0 || task.OutputAssetID != nil || task.Error != nil || task.Status != "queued" {
			return fault.New(409, "media_binding_conflict", "素材处理任务不再处于本次排队状态")
		}
		if cancelled && task.Revision >= 1 {
			return context.Canceled
		}
		if cancelled || task.Revision != 0 {
			return fault.New(409, "media_binding_conflict", "素材处理任务修订与本次准入不符")
		}
		var state string
		if err = tx.QueryRowContext(ctx, `SELECT processing_status FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, h.plan.Descriptor.AssetID, h.plan.Project).Scan(&state); err != nil {
			return err
		}
		if state != "queued" {
			return fault.New(409, "media_binding_conflict", "素材处理元数据状态已变化")
		}
		now := stamp()
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_go_media_attempts_v1 SET phase='issued',updated_at=? WHERE task_id=? AND phase='reserved'`, now, h.plan.ID); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status='running',progress=1,revision=revision+1,started_at=COALESCE(started_at,?),updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status='queued' AND cancel_requested=0 AND revision=0`, now, now, h.plan.ID, h.plan.Owner, h.plan.Project); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status='processing',error=NULL,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND processing_status='queued'`, now, h.plan.Descriptor.AssetID, h.plan.Project)
	})
	if err != nil {
		var commit *sqlite.CommitError
		if errors.As(err, &commit) {
			err = projectassets.PreserveMediaUncertainty(err)
		}
		return projectassets.MediaPlan{}, err
	}
	var clone projectassets.MediaPlan
	err = json.Unmarshal(h.frozen, &clone)
	return clone, err
}
func (h *OwnedProjectMedia) Check(ctx context.Context, fresh func(context.Context) error) error {
	if h == nil || h.store == nil || fresh == nil {
		return fault.New(403, "media_owner_required", "缺少素材处理当前授权")
	}
	if err := fresh(ctx); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "issued"); err != nil {
			return err
		}
		task, err := loadExportTask(ctx, tx, h.plan.Owner, h.plan.Project, h.plan.ID)
		if err != nil {
			return err
		}
		if task.Status != "running" {
			return fault.New(409, "media_binding_conflict", "素材处理任务状态已变化")
		}
		var cancelled bool
		if err = tx.QueryRowContext(ctx, `SELECT cancel_requested FROM video_editor_tasks WHERE id=?`, h.plan.ID).Scan(&cancelled); err != nil {
			return err
		}
		if cancelled {
			return context.Canceled
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=? AND processing_status='processing')`, h.plan.Descriptor.AssetID, h.plan.Project).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fault.New(409, "media_binding_conflict", "素材处理元数据已变化")
		}
		return nil
	})
}
