package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type mediaEvidence struct {
	Version     int                            `json:"version"`
	Plan        projectassets.MediaPlan        `json:"plan"`
	Nonce       string                         `json:"nonce"`
	Observation projectassets.MediaObservation `json:"observation"`
}

func (h *OwnedProjectMedia) Receipt(observation projectassets.MediaObservation) ([]byte, error) {
	if h == nil || len(h.nonce) != 64 {
		return nil, fault.New(403, "media_owner_required", "缺少本次媒体观察凭据")
	}
	if _, err := observation.Bytes(h.plan); err != nil {
		return nil, err
	}
	return json.Marshal(mediaEvidence{1, h.plan, h.nonce, observation})
}
func (s *ProjectAssetIntakes) readMediaEvidence(raw []byte) (*OwnedProjectMedia, mediaEvidence, error) {
	var evidence mediaEvidence
	invalid := fault.New(409, "media_observation_invalid", "媒体私有观察凭据无效")
	if len(raw) > 2<<20 {
		return nil, evidence, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&evidence) != nil || evidence.Version != 1 || len(evidence.Nonce) != 64 {
		return nil, evidence, invalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, evidence, invalid
	}
	if _, err := evidence.Observation.Bytes(evidence.Plan); err != nil {
		return nil, evidence, err
	}
	frozen, err := evidence.Plan.Bytes()
	if err != nil {
		return nil, evidence, err
	}
	return &OwnedProjectMedia{store: s, plan: evidence.Plan, frozen: frozen, nonce: evidence.Nonce}, evidence, nil
}
func mediaObservationRecord(raw []byte, evidence mediaEvidence) (string, error) {
	value, err := json.Marshal(struct {
		SHA         string                         `json:"receipt_sha256"`
		Observation projectassets.MediaObservation `json:"observation"`
	}{assetIntakeHash(raw), evidence.Observation})
	return string(value), err
}

// ObserveMedia records facts from the private journal, never execution rights.
// A confirmed result cannot be replaced by an older failure or cancellation.
func (s *ProjectAssetIntakes) ObserveMedia(ctx context.Context, raw []byte) error {
	h, evidence, err := s.readMediaEvidence(raw)
	if err != nil {
		return err
	}
	record, err := mediaObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	return mediaObservedTransaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "issued", "observed", "unknown", "completed", "failed", "cancelled"); err != nil {
			return err
		}
		var phase string
		var previous sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_media_attempts_v1 WHERE task_id=?`, h.plan.ID).Scan(&phase, &previous); err != nil {
			return err
		}
		if previous.Valid && previous.String == record {
			return nil
		}
		if phase == "observed" || phase == "completed" || phase == "failed" || phase == "cancelled" {
			return fault.New(409, "media_observation_conflict", "已确认媒体事实不能被其他观察覆盖")
		}
		next := "observed"
		if evidence.Observation.Status == "unknown" {
			next = "unknown"
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_media_attempts_v1 SET phase=?,observation=?,updated_at=? WHERE task_id=? AND phase=?`, next, record, stamp(), h.plan.ID, phase)
	})
}

type MediaArtifactVerifier interface {
	Verify(context.Context, projectassets.MediaPlan, projectassets.MediaObservation) error
}

// SettleMedia only delivers already observed results. It cannot issue a job;
// source metadata/task/native receipt are committed in the same transaction.
func (s *ProjectAssetIntakes) SettleMedia(ctx context.Context, raw []byte, files MediaArtifactVerifier, fresh func(context.Context) error) error {
	h, evidence, err := s.readMediaEvidence(raw)
	if err != nil {
		return err
	}
	observation := evidence.Observation
	if observation.Status == "unknown" {
		return fault.New(409, "media_result_unconfirmed", "媒体执行未确认，保留任务与原件")
	}
	if files == nil {
		return fault.New(503, "media_files_unavailable", "媒体结果保管端口未连接")
	}
	// A recovered private observation grants no new visibility. First publication
	// needs current authorization; only an already committed public result may
	// be acknowledged without the old browser session.
	var previousPhase, previousRecord string
	if err = h.check(ctx, s.db, "observed", "completed", "failed", "cancelled"); err != nil {
		return err
	}
	if err = s.db.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_media_attempts_v1 WHERE task_id=?`, h.plan.ID).Scan(&previousPhase, &previousRecord); err != nil {
		return err
	}
	record, err := mediaObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	if previousRecord != record {
		return fault.New(409, "media_observation_conflict", "媒体结果与已观察回执不符")
	}
	if previousPhase == observation.Status {
		return nil
	}
	firstPublication := observation.Status == "completed"
	if firstPublication {
		if fresh == nil {
			return fault.New(403, "media_publication_authorization_required", "私有媒体结果需要当前账号授权才能首次发布")
		}
		if err = fresh(ctx); err != nil {
			return err
		}
	}
	// Full byte custody checks are outside the source SQL lock. The durable
	// immutable manifest and its hash stay bound to the exact observed receipt.
	if err = files.Verify(ctx, h.plan, observation); err != nil {
		return err
	}
	if firstPublication {
		if err = fresh(ctx); err != nil {
			return err
		}
	}
	return mediaObservedTransaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "observed", "completed", "failed", "cancelled"); err != nil {
			return err
		}
		var phase, stored string
		if err := tx.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_media_attempts_v1 WHERE task_id=?`, h.plan.ID).Scan(&phase, &stored); err != nil {
			return err
		}
		if stored != record {
			return fault.New(409, "media_observation_conflict", "媒体结果与已观察回执不符")
		}
		if phase == observation.Status {
			return nil
		}
		if phase != "observed" {
			return fault.New(409, "media_phase_conflict", "媒体结算阶段不符")
		}
		task, err := loadExportTask(ctx, tx, h.plan.Owner, h.plan.Project, h.plan.ID)
		if err != nil {
			return err
		}
		if task.Status != "running" {
			return fault.New(409, "media_binding_conflict", "媒体来源任务不再运行")
		}
		now := stamp()
		processing := "failed"
		progress := task.Progress
		var problem any
		if observation.Problem != "" {
			problem = observation.Problem
		}
		if observation.Status == "cancelled" && problem == nil {
			problem = "剪辑素材处理已取消"
		}
		if observation.Status == "completed" {
			processing = "ready"
			progress = 100
		}
		probe := string(observation.Result.Probe)
		if probe == "" {
			probe = "{}"
		}
		if !json.Valid([]byte(probe)) {
			return fault.New(409, "media_observation_invalid", "媒体探测事实无效")
		}
		if observation.Status == "completed" {
			var proxy, thumbnail, waveform any
			if v, ok := observation.Result.Variants["proxy"]; ok {
				proxy = v.Filename
			}
			if v, ok := observation.Result.Variants["thumbnail"]; ok {
				thumbnail = v.Filename
			}
			if v, ok := observation.Result.Variants["waveform"]; ok {
				waveform = v.Filename
			}
			if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status=?,probe=?,fingerprint=?,proxy_filename=?,thumbnail_filename=?,waveform_filename=?,error=?,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND processing_status='processing'`, processing, probe, observation.Result.Fingerprint, proxy, thumbnail, waveform, problem, now, h.plan.Descriptor.AssetID, h.plan.Project); err != nil {
				return err
			}
		} else if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status=?,probe=?,error=?,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND processing_status='processing'`, processing, probe, problem, now, h.plan.Descriptor.AssetID, h.plan.Project); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status=?,progress=?,error=?,revision=revision+1,finished_at=?,updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status='running' AND revision=?`, observation.Status, progress, problem, now, now, h.plan.ID, h.plan.Owner, h.plan.Project, task.Revision); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_media_dispatches SET checked_at=? WHERE task_id=? AND owner_user_id=? AND project_id=? AND asset_id=? AND historical=0`, now, h.plan.ID, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_media_attempts_v1 SET phase=?,updated_at=? WHERE task_id=? AND phase='observed'`, observation.Status, now, h.plan.ID)
	})
}

// Lost COMMIT acknowledgement is execution uncertainty even when its cause is
// context.Canceled; callers keep the observed files and journal for delivery.
func mediaObservedTransaction(ctx context.Context, db *sql.DB, callback func(*sql.Tx) error) error {
	err := sqlite.Transaction(ctx, db, callback)
	var commit *sqlite.CommitError
	if errors.As(err, &commit) {
		return projectassets.PreserveMediaUncertainty(err)
	}
	return err
}
