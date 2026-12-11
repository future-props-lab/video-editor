package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// ReconcileExportObservation only queries a prior asset publication. It never
// acquires a live export handle, recreates missing output, renders, or publishes.
func (s *VideoExportStore) ReconcileExportObservation(ctx context.Context, raw []byte, publications exporting.PublicationRepository) ([]byte, error) {
	var removed exportEvidence
	if json.Unmarshal(raw, &removed) == nil {
		var owner, project, binding, nonce, receipt string
		err := s.db.QueryRowContext(ctx, `SELECT owner_user_id,project_id,binding_sha256,nonce_sha256,receipt_sha256 FROM video_go_export_removals_v1 WHERE task_id=?`, removed.Binding.Task).Scan(&owner, &project, &binding, &nonce, &receipt)
		if err == nil {
			encoded, _ := json.Marshal(removed.Binding)
			if owner != removed.Binding.Owner || project != removed.Binding.Project || binding != exportHash(encoded) || nonce != exportHash([]byte(removed.Nonce)) || receipt != exportHash(raw) {
				return nil, fault.New(409, "render_binding_conflict", "已删除成片的私有证据不匹配")
			}
			return nil, exporting.ErrExportRemoved
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	h, evidence, err := s.readEvidence(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err = h.checkAttempt(ctx, s.db, "admitted", "issued", "rendered", "publishing", "unknown", "completed", "failed", "cancelled", "settled"); err != nil {
		return nil, err
	}
	o := evidence.Observation
	switch o.Phase {
	case "completed", "failed", "cancelled":
		return raw, nil
	case "publishing":
		if publications == nil || o.Output.Partial || o.Output.Truncated || o.Output.ByteSize <= 0 || !json.Valid(o.Output.Probe) {
			break
		}
		var request exporting.Request
		if json.Unmarshal(h.frozen, &request) == nil && len(request.Segments) > 0 {
			repo, ok := publications.(exporting.SegmentPublicationReceipts)
			if !ok {
				break
			}
			var outputs struct {
				Segments []exporting.SegmentOutput `json:"segments"`
			}
			if json.Unmarshal(o.Output.Probe, &outputs) != nil {
				break
			}
			previous, e := repo.PriorSegments(ctx, h.owner, h.project, h.task, outputs.Segments)
			if e != nil {
				return nil, e
			}
			if len(previous) == 0 {
				break
			}
			if request.Destination != nil {
				if s.Handoffs == nil {
					return nil, segmentUnknown()
				}
				handoff, e := s.Handoffs.Reconcile(ctx, h.owner, h.project, h.task, request, previous)
				if errors.Is(e, exporting.ErrSegmentAborted) {
					evidence.Observation.Phase = "cancelled"
					evidence.Observation.Problem = "视觉分段交接已取消，原件已保留"
					return json.Marshal(evidence)
				}
				if e != nil {
					return nil, e
				}
				evidence.Observation.Handoff = handoff
			}
			evidence.Observation.Phase = "completed"
			evidence.Observation.Segments = previous
			evidence.Observation.Problem = ""
			return json.Marshal(evidence)
		}
		scope, err := exportStage(h, o)
		if err != nil {
			return nil, err
		}
		prior, err := s.priorObservedPublication(ctx, h, scope, publications)
		if err != nil {
			return nil, err
		}
		if prior == nil {
			break
		}
		if request.PrepareMedia {
			if err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { return prepareOutputMedia(ctx, tx, h.project, *prior, o.Output) }); err != nil {
				return nil, err
			}
			ready, e := s.OutputMediaReady(ctx, h.project, prior.ID)
			if e != nil || !ready {
				return nil, fault.New(409, "render_outcome_unknown", "已发布原件的媒体准备仍待核对，未重新执行")
			}
		}
		evidence.Observation.Phase = "completed"
		evidence.Observation.Published = prior
		evidence.Observation.Problem = ""
		return json.Marshal(evidence)
	}
	return nil, fault.New(409, "render_outcome_unknown", "旧导出只有未确认事实，保留原任务且不重放")
}
