package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// RejectUnpublished is used only after this live controller has confirmed no
// asset write is in flight. Unknown/issued publication outcomes never call it.
// A missing/failed prior query is not proof of rollback.
func (h *OwnedProjectIntake) RejectUnpublished(ctx context.Context, raw []byte, publications ProjectAssetReceiptReader) error {
	if h == nil || h.store == nil || publications == nil {
		return fault.New(503, "asset_receipts_unavailable", "原件回执端口未连接")
	}
	proof, evidence, err := h.store.readEvidence(ctx, raw)
	if err != nil {
		return err
	}
	if evidence.Observation.Phase != "rejected" || len(evidence.Observation.Originals) > 0 || proof.nonce != h.nonce || string(proof.frozen) != string(h.frozen) {
		return fault.New(409, "intake_binding_conflict", "素材拒绝观察与本次意图不符")
	}
	scope, err := h.plan.Publication()
	if err != nil {
		return err
	}
	prior, err := publications.Prior(ctx, scope)
	if err != nil {
		return err
	}
	if prior != nil {
		return fault.New(409, "intake_publication_confirmed", "原件已出版，不能拒绝原摄取")
	}
	record, err := intakeObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	return mediaObservedTransaction(ctx, h.store.db, func(tx *sql.Tx) error {
		var state, phase string
		if err := tx.QueryRowContext(ctx, `SELECT i.state,n.phase FROM video_asset_intakes i JOIN video_go_asset_intakes_v1 n ON n.intake_id=i.id WHERE i.id=?`, h.plan.ID).Scan(&state, &phase); err != nil {
			return err
		}
		if state == "rejected" && phase == "rejected" {
			if err := h.checkState(ctx, tx, "rejected", "rejected"); err != nil {
				return err
			}
			var previous string
			if err := tx.QueryRowContext(ctx, `SELECT observation FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&previous); err != nil {
				return err
			}
			if previous == record {
				return nil
			}
			return fault.New(409, "intake_observation_conflict", "摄取已确认其他拒绝事实")
		}
		if err := h.check(ctx, tx, phase); err != nil {
			return err
		}
		if phase != "reserved" && phase != "staging" && phase != "publishing" {
			return fault.New(409, "intake_phase_conflict", "不能把已出版或未知摄取改为拒绝")
		}
		now := stamp()
		if err := projectAssetWriteOne(ctx, tx, `UPDATE video_asset_intakes SET state='rejected',assertion='',checked_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND state='pending'`, now, h.plan.ID, h.plan.Owner, h.plan.Project); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_asset_intakes_v1 SET phase='rejected',observation=?,updated_at=? WHERE intake_id=? AND phase=?`, record, now, h.plan.ID, phase)
	})
}
