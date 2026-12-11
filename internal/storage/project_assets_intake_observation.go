package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type intakeEvidence struct {
	Version     int                             `json:"version"`
	Plan        projectassets.IntakePlan        `json:"plan"`
	Nonce       string                          `json:"nonce"`
	Observation projectassets.IntakeObservation `json:"observation"`
}

func (h *OwnedProjectIntake) Receipt(observation projectassets.IntakeObservation) ([]byte, error) {
	if h == nil || len(h.nonce) != 64 {
		return nil, fault.New(403, "intake_owner_required", "缺少本次摄取私有观察凭据")
	}
	if err := observation.Validate(h.plan); err != nil {
		return nil, err
	}
	return json.Marshal(intakeEvidence{1, h.plan, h.nonce, observation})
}
func (s *ProjectAssetIntakes) readEvidence(ctx context.Context, raw []byte) (*OwnedProjectIntake, intakeEvidence, error) {
	var evidence intakeEvidence
	if len(raw) > 1<<20 {
		return nil, evidence, fault.New(413, "intake_observation_too_large", "素材摄取观察超过容量")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&evidence) != nil || evidence.Version != 1 || len(evidence.Nonce) != 64 || evidence.Observation.Validate(evidence.Plan) != nil {
		return nil, evidence, fault.New(409, "intake_observation_invalid", "素材摄取观察凭据无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, evidence, fault.New(409, "intake_observation_invalid", "素材摄取观察凭据有多余内容")
	}
	frozen, err := evidence.Plan.Bytes()
	if err != nil {
		return nil, evidence, err
	}
	handle := &OwnedProjectIntake{store: s, plan: evidence.Plan, frozen: frozen, nonce: evidence.Nonce}
	return handle, evidence, nil
}
func intakeObservationRecord(raw []byte, evidence intakeEvidence) (string, error) {
	value := struct {
		ReceiptSHA256 string                          `json:"receipt_sha256"`
		Observation   projectassets.IntakeObservation `json:"observation"`
	}{assetIntakeHash(raw), evidence.Observation}
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

// Observe preserves facts without creating a live handle or issuing a write.
// The raw nonce stays only in the private journal; SQL holds its hash and facts.
func (s *ProjectAssetIntakes) Observe(ctx context.Context, raw []byte) error {
	h, evidence, err := s.readEvidence(ctx, raw)
	if err != nil {
		return err
	}
	record, err := intakeObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, ""); err != nil {
			return err
		}
		var phase string
		var old sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&phase, &old); err != nil {
			return err
		}
		if old.Valid && old.String == record {
			return nil
		}
		rank := map[string]int{"reserved": 0, "staging": 1, "publishing": 2, "published": 3, "unknown": 4, "registered": 5, "rejected": 5}
		previous, known := rank[phase]
		if !known {
			return fault.New(409, "intake_phase_unknown", "原摄取阶段未知，保留后核对")
		}
		next := evidence.Observation.Phase
		if next == "rejected" || next == "registered" || phase == "registered" || phase == "rejected" || rank[next] < previous || phase == "reserved" && next != "reserved" && next != "unknown" && next != "rejected" {
			return fault.New(409, "intake_observation_conflict", "原摄取阶段不能被旧观察覆盖")
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_asset_intakes_v1 SET phase=?,observation=?,updated_at=? WHERE intake_id=? AND phase=?`, next, record, stamp(), h.plan.ID, phase)
	})
}
