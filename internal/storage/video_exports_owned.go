package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/future-props-lab/video-editor/internal/project"
)

// OwnedVideoExport is intentionally neither constructible from task JSON nor
// recoverable from a queued row. Only this admission may claim its frozen work.
// An uncertain claim consumes the handle; it must be inspected, not reissued.
type OwnedVideoExport struct {
	store                *Projects
	scopes               *project.ExportReferenceScopes
	nonce                string
	owner, project, task string
	kind                 string
	frozen               []byte
	snapshot, payload    []byte
	pins                 retention.Prepared
	mu                   sync.Mutex
	attempted            bool
}

func (*OwnedVideoExport) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("live video export handle is private")
}
func (h *OwnedVideoExport) Issue(ctx context.Context, fresh func(context.Context) error) (exporting.Request, error) {
	if h == nil || h.store == nil || h.owner == "" || h.project == "" || h.task == "" || fresh == nil {
		return exporting.Request{}, fault.New(403, "render_owner_required", "只有本次准入的成片控制器可以执行")
	}
	if err := fresh(ctx); err != nil {
		return exporting.Request{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempted {
		return exporting.Request{}, fault.New(409, "render_already_claimed", "成片任务已领取或结果未确认")
	}
	h.attempted = true
	var request exporting.Request
	if json.Unmarshal(h.frozen, &request) != nil || request.Validate() != nil {
		return request, fault.New(409, "render_binding_conflict", "本次成片快照无效")
	}
	err := sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.checkAttempt(ctx, tx, "admitted"); err != nil {
			return err
		}
		task, err := loadExportTask(ctx, tx, h.owner, h.project, h.task)
		if err != nil {
			return err
		}
		if h.pins.IntentID == "" || h.pins.Owner != h.owner {
			return fault.New(403, "export_reference_scope_required", "导出原件保留未确认")
		}
		var pinDigest, pinIntent, pinState, pinResult string
		var pinRevision sql.NullInt64
		var pinDeleted bool
		if err = tx.QueryRowContext(ctx, `SELECT change_sha256,asset_intent_id,state,delivered_result,resource_revision,deleted FROM video_reference_mutations WHERE owner_user_id=? AND request_id=?`, h.owner, h.pins.RequestID).Scan(&pinDigest, &pinIntent, &pinState, &pinResult, &pinRevision, &pinDeleted); err != nil {
			return err
		}
		var receipt assets.ReferenceReceipt
		if pinDigest != h.pins.Digest || pinIntent != h.pins.IntentID || pinState != "delivered" || !pinRevision.Valid || pinRevision.Int64 != 0 || pinDeleted || json.Unmarshal([]byte(pinResult), &receipt) != nil || receipt.State != "committed" || receipt.ResourceRevision == nil || *receipt.ResourceRevision != 0 {
			return fault.New(409, "export_reference_scope_conflict", "导出原件保留与本次准入不符")
		}
		var owner, project, frozen string
		var settled bool
		if err = tx.QueryRowContext(ctx, `SELECT owner_user_id,project_id,frozen,settled FROM video_render_dispatches WHERE task_id=?`, h.task).Scan(&owner, &project, &frozen, &settled); err != nil {
			return err
		}
		if owner != h.owner || project != h.project || frozen != string(h.frozen) || settled {
			return fault.New(409, "render_binding_conflict", "成片分发与准入范围不符")
		}
		var snapshot, payload string
		if err = tx.QueryRowContext(ctx, `SELECT snapshot_document,request_payload FROM video_editor_tasks WHERE id=?`, h.task).Scan(&snapshot, &payload); err != nil {
			return err
		}
		if snapshot != string(h.snapshot) || payload != string(h.payload) || task.Kind != h.taskKind() || task.Progress != 0 || task.OutputAssetID != nil || task.Error != nil {
			return fault.New(409, "render_binding_conflict", "成片任务内容与本次准入不符")
		}
		var cancelled bool
		if err = tx.QueryRowContext(ctx, `SELECT cancel_requested FROM video_editor_tasks WHERE id=?`, h.task).Scan(&cancelled); err != nil {
			return err
		}
		if cancelled && task.Status == "queued" && task.Revision >= 1 {
			return context.Canceled
		}
		if task.Revision != 0 {
			return fault.New(409, "render_binding_conflict", "排队任务修订与本次准入不符")
		}
		if cancelled || task.Status != "queued" {
			return fault.New(409, "render_not_queued", "成片任务不再排队")
		}
		now := stamp()
		if err := exportWriteOne(ctx, tx, `UPDATE video_go_export_attempts_v1 SET phase='issued',updated_at=? WHERE task_id=? AND phase='admitted'`, now, h.task); err != nil {
			return err
		}
		return exportWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status='running',progress=1,revision=revision+1,started_at=COALESCE(started_at,?),updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status='queued' AND cancel_requested=0`, now, now, h.task, h.owner, h.project)
	})
	if err != nil {
		var uncertain *sqlite.CommitError
		if errors.As(err, &uncertain) {
			return exporting.Request{}, &exporting.IssueOutcomeUnknown{Cause: err}
		}
		return exporting.Request{}, err
	}
	return request, nil
}

func (h *OwnedVideoExport) taskKind() string {
	if h.kind == "" {
		return "render"
	}
	return h.kind
}
