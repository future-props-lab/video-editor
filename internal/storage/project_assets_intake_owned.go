package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func (h *OwnedProjectIntake) check(ctx context.Context, q query, phase string) error {
	return h.checkState(ctx, q, phase, "pending")
}
func (h *OwnedProjectIntake) checkState(ctx context.Context, q query, phase, sourceState string) error {
	if h == nil || h.store == nil || len(h.nonce) != 64 {
		return fault.New(403, "intake_owner_required", "缺少本次素材摄取执行权")
	}
	scope, err := h.plan.Publication()
	if err != nil {
		return err
	}
	target, err := h.plan.Target()
	if err != nil {
		return err
	}
	var owner, project, currentTarget, assertion, state, nonce, binding, operation, currentPhase, frozen string
	var count int
	err = q.QueryRowContext(ctx, `SELECT i.owner_user_id,i.project_id,i.target_path,i.assertion,i.expected_count,i.state,n.nonce_sha256,n.binding_sha256,n.operation,n.phase,n.frozen FROM video_asset_intakes i JOIN video_go_asset_intakes_v1 n ON n.intake_id=i.id WHERE i.id=?`, h.plan.ID).Scan(&owner, &project, &currentTarget, &assertion, &count, &state, &nonce, &binding, &operation, &currentPhase, &frozen)
	if err != nil {
		return err
	}
	if owner != scope.Owner || project != scope.Project || currentTarget != target || assertion != "" || count != scope.ExpectedCount || state != sourceState || nonce != assetIntakeHash([]byte(h.nonce)) || binding != assetIntakeHash(h.frozen) || frozen != string(h.frozen) || operation != h.plan.Action || phase != "" && currentPhase != phase {
		return fault.New(409, "intake_binding_conflict", "素材摄取意图或私有领取与冻结范围不符")
	}
	return nil
}

// Issue authorizes only this live admission. Neither an old pending row nor a
// restart can construct this handle or execute a stage/copy by reading its JSON.
func (h *OwnedProjectIntake) Issue(ctx context.Context, fresh func(context.Context) error) (projectassets.IntakePlan, error) {
	if h == nil || h.store == nil || fresh == nil {
		return projectassets.IntakePlan{}, fault.New(403, "intake_owner_required", "只有本次摄取可以准备原件")
	}
	if err := fresh(ctx); err != nil {
		return projectassets.IntakePlan{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.issued {
		return projectassets.IntakePlan{}, fault.New(409, "intake_already_issued", "素材摄取已领取或结果未确认")
	}
	h.issued = true
	err := sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "reserved"); err != nil {
			return err
		}
		if _, err := load(ctx, tx, h.plan.Owner, h.plan.Project); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_asset_intakes_v1 SET phase='staging',updated_at=? WHERE intake_id=? AND phase='reserved'`, stamp(), h.plan.ID)
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if errors.As(err, &unknown) {
			err = &projectassets.IntakeIssueUnknown{Cause: err}
		}
		return projectassets.IntakePlan{}, err
	}
	var clone projectassets.IntakePlan
	if err = json.Unmarshal(h.frozen, &clone); err != nil {
		return clone, err
	}
	return clone, nil
}
func (h *OwnedProjectIntake) Check(ctx context.Context, fresh func(context.Context) error) error {
	if h == nil || h.store == nil || fresh == nil {
		return fault.New(403, "intake_owner_required", "缺少素材摄取当前授权")
	}
	if err := fresh(ctx); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "staging"); err != nil {
			return err
		}
		_, err := load(ctx, tx, h.plan.Owner, h.plan.Project)
		return err
	})
}
