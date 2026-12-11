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

// RestoreRegistration delivers known original publication only. It never
// returns a live media handle. A provably unissued native reservation becomes
// a known not-started cancellation, preserving the original for explicit retry.
func (s *ProjectAssetIntakes) RestoreRegistration(ctx context.Context, raw []byte, reader ProjectAssetReceiptReader, originals projectassets.OriginalReader) error {
	if len(raw) > 1<<20 {
		return fault.New(413, "intake_observation_too_large", "素材登记观察超过容量")
	}
	var evidence registrationEvidence
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&evidence) != nil || evidence.Intake.Version != 1 || len(evidence.Intake.Nonce) != 64 || evidence.Intake.Observation.Phase != "published" || evidence.Intake.Observation.Validate(evidence.Intake.Plan) != nil || len(evidence.Media) != len(evidence.Intake.Observation.Originals) {
		return fault.New(409, "intake_observation_invalid", "素材登记观察无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return fault.New(409, "intake_observation_invalid", "素材登记观察有多余数据")
	}
	frozen, err := evidence.Intake.Plan.Bytes()
	if err != nil {
		return err
	}
	h := &OwnedProjectIntake{store: s, plan: evidence.Intake.Plan, frozen: frozen, nonce: evidence.Intake.Nonce}
	seen := map[string]bool{}
	for index, admission := range evidence.Media {
		plan, fact := admission.Plan, evidence.Intake.Observation.Originals[index]
		if _, err := plan.Bytes(); err != nil {
			return err
		}
		if len(admission.Nonce) != 64 || seen[plan.ID] || plan.Owner != h.plan.Owner || plan.Project != h.plan.Project || plan.IntakeID != h.plan.ID || plan.Descriptor.AssetID != fact.Original.ID || plan.Descriptor.Filename != fact.Description.Filename || plan.Descriptor.MIME != fact.Description.MIMEType || plan.Descriptor.Kind != fact.Original.Kind || plan.Descriptor.ByteSize != fact.Description.ByteSize || plan.Descriptor.SHA256 != fact.Description.ContentSHA256 {
			return fault.New(409, "media_binding_conflict", "素材登记计划与确认原件不符")
		}
		seen[plan.ID] = true
	}
	snapshot, err := s.Get(ctx, h.plan.Owner, h.plan.Project, h.plan.ID)
	if err != nil {
		return err
	}
	if snapshot.State == "pending" {
		if err = h.check(ctx, s.db, "published"); err != nil {
			return err
		}
		registration := &MediaRegistration{parent: h, evidence: evidence, raw: append([]byte{}, raw...)}
		_, err = registration.register(ctx, reader, originals, false, nil)
		return err
	}
	if snapshot.State != "settled" {
		return fault.New(409, "intake_binding_conflict", "素材登记来源状态不符")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := h.checkState(ctx, tx, "registered", "settled"); err != nil {
			return err
		}
		var stored string
		if err := tx.QueryRowContext(ctx, `SELECT observation FROM video_go_asset_intakes_v1 WHERE intake_id=?`, h.plan.ID).Scan(&stored); err != nil {
			return err
		}
		var record struct {
			SHA string `json:"receipt_sha256"`
		}
		if json.Unmarshal([]byte(stored), &record) != nil || record.SHA != assetIntakeHash(raw) {
			return fault.New(409, "intake_observation_conflict", "素材登记回执与已确认事务不符")
		}
		for _, admission := range evidence.Media {
			if err := cancelUnissuedRegisteredMedia(ctx, tx, s, admission); err != nil {
				return err
			}
		}
		return nil
	})
}
func cancelUnissuedRegisteredMedia(ctx context.Context, tx *sql.Tx, store *ProjectAssetIntakes, admission mediaAdmission) error {
	var phase string
	err := tx.QueryRowContext(ctx, `SELECT phase FROM video_go_media_attempts_v1 WHERE task_id=?`, admission.Plan.ID).Scan(&phase)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	switch phase {
	case "issued", "observed", "unknown", "completed", "failed", "cancelled", "settled":
		return nil
	case "reserved":
	default:
		return fault.New(409, "media_phase_unknown", "原素材处理阶段未知，保留后核对")
	}
	frozen, err := admission.Plan.Bytes()
	if err != nil {
		return err
	}
	h := &OwnedProjectMedia{store: store, plan: admission.Plan, nonce: admission.Nonce, frozen: frozen}
	if err = h.check(ctx, tx, "reserved"); err != nil {
		return err
	}
	task, err := loadExportTask(ctx, tx, h.plan.Owner, h.plan.Project, h.plan.ID)
	if err != nil {
		return err
	}
	if task.Status != "queued" || task.Progress != 0 || task.OutputAssetID != nil || task.Error != nil {
		return fault.New(409, "media_binding_conflict", "未开始素材任务的来源状态不符")
	}
	now := stamp()
	message := "服务重启前未开始处理，原件已保留，请显式重试"
	if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status='cancelled',error=?,revision=revision+1,finished_at=?,updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status='queued' AND revision=?`, message, now, now, h.plan.ID, h.plan.Owner, h.plan.Project, task.Revision); err != nil {
		return err
	}
	if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status='failed',error=?,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND processing_status='queued'`, message, now, h.plan.Descriptor.AssetID, h.plan.Project); err != nil {
		return err
	}
	return projectAssetWriteOne(ctx, tx, `UPDATE video_go_media_attempts_v1 SET phase='cancelled',updated_at=? WHERE task_id=? AND phase='reserved'`, now, h.plan.ID)
}
