package storage

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// ReconcileExportObservation only queries a prior asset publication. It never
// acquires a live export handle, recreates missing output, renders, or publishes.
func (s *VideoExportStore) ReconcileExportObservation(ctx context.Context, raw []byte, publications exporting.PublicationRepository) ([]byte, error) {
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
		evidence.Observation.Phase = "completed"
		evidence.Observation.Published = prior
		evidence.Observation.Problem = ""
		return json.Marshal(evidence)
	}
	return nil, fault.New(409, "render_outcome_unknown", "旧导出只有未确认事实，保留原任务且不重放")
}
