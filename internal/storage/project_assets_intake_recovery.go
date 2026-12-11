package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

// RecoverIntakeRecord can only reject provably unsubmitted native intents or
// deliver an exact existing publication. It never calls Stage/Publish/Issue.
func (a ProjectIntakeControllerStore) RecoverIntakeRecord(ctx context.Context, raw []byte, persist func(string, []byte) error) error {
	h, evidence, err := a.Store.readEvidence(ctx, raw)
	if err != nil {
		return err
	}
	if persist == nil {
		return fault.New(503, "intake_journal_unavailable", "摄取恢复journal未连接")
	}
	snapshot, err := a.Store.Get(ctx, h.plan.Owner, h.plan.Project, h.plan.ID)
	if err != nil {
		return err
	}
	if snapshot.State == "settled" {
		return h.checkState(ctx, a.Store.db, "registered", "settled")
	}
	if snapshot.State == "rejected" {
		return h.checkState(ctx, a.Store.db, "rejected", "rejected")
	}
	phase := evidence.Observation.Phase
	if phase == "reserved" || phase == "staging" || phase == "rejected" {
		var expected string
		if err = a.Store.db.QueryRowContext(ctx, `SELECT phase FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&expected); err != nil {
			return err
		}
		if phase != "rejected" && expected != "reserved" && expected != "staging" {
			return projectassets.PreserveMediaUncertainty(fault.New(409, "intake_phase_conflict", "摄取阶段已越过明确未出版边界"))
		}
		// A rejected journal can precede its source transaction acknowledgement.
		if phase == "rejected" {
			if err = a.Store.db.QueryRowContext(ctx, `SELECT phase FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&expected); err != nil {
				return err
			}
			if expected != "reserved" && expected != "staging" && expected != "publishing" {
				return projectassets.PreserveMediaUncertainty(fault.New(409, "intake_rejection_unconfirmed", "拒绝观察与来源阶段待核对"))
			}
		}
		if err = h.check(ctx, a.Store.db, expected); err != nil {
			return err
		}
		rejection, err := h.Receipt(projectassets.IntakeObservation{Phase: "rejected", Problem: "服务重启前未出版原件，未重新执行"})
		if err != nil {
			return err
		}
		// RejectUnpublished rechecks the actual original receipt. A query failure or
		// an already accepted publication cannot be guessed into rejection.
		scope, err := h.plan.Publication()
		if err != nil {
			return err
		}
		prior, err := a.Publication.Prior(ctx, scope)
		if err != nil {
			return err
		}
		if prior != nil {
			return projectassets.PreserveMediaUncertainty(fault.New(409, "intake_publication_unconfirmed", "已有原件出版事实，保留后核对"))
		}
		if phase == "rejected" {
			rejection = raw
		}
		if err = persist("intake-"+h.plan.ID, rejection); err != nil {
			return err
		}
		return h.RejectUnpublished(ctx, rejection, a.Publication)
	}
	if phase != "publishing" && phase != "published" && phase != "unknown" {
		return projectassets.PreserveMediaUncertainty(fault.New(409, "intake_phase_unknown", "原摄取观察阶段未知"))
	}
	scope, err := h.plan.Publication()
	if err != nil {
		return err
	}
	prior, err := a.Publication.Prior(ctx, scope)
	if err != nil {
		return err
	}
	if prior == nil {
		return projectassets.PreserveMediaUncertainty(fault.New(409, "asset_publication_unconfirmed", "原件出版尚未确认，未重新执行"))
	}
	observation := evidence.Observation
	observation.Phase = "published"
	observation.Problem = ""
	evidence.Observation = observation
	if err = verifyRegistrationOriginals(ctx, registrationEvidence{Intake: evidence}, a.Publication, a.Originals); err != nil {
		return err
	}
	published, err := h.Receipt(observation)
	if err != nil {
		return err
	}
	if err = persist("intake-"+h.plan.ID, published); err != nil {
		return err
	}
	record, err := intakeObservationRecord(published, evidence)
	if err != nil {
		return err
	}
	if err = mediaObservedTransaction(ctx, a.Store.db, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, `SELECT phase FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&current); err != nil {
			return err
		}
		if current != "publishing" && current != "published" && current != "unknown" {
			return fault.New(409, "intake_phase_conflict", "来源摄取阶段不允许出版恢复")
		}
		if err := h.check(ctx, tx, current); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_asset_intakes_v1 SET phase='published',observation=?,updated_at=? WHERE intake_id=? AND phase=?`, record, stamp(), h.plan.ID, current)
	}); err != nil {
		return err
	}
	registration, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		return err
	}
	if err = persist("registration-"+h.plan.ID, registration.Receipt()); err != nil {
		return err
	}
	return a.Store.RestoreRegistration(ctx, registration.Receipt(), a.Publication, a.Originals)
}
