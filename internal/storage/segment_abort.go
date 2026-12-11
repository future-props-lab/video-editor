package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// Only the live operation may make this pre-commit cancellation decision.
// A lost abort response is queried later, never automatically sent again.
func (s SegmentDeliveries) abortLive(ctx context.Context, owner, connection string, scope protocol.SegmentHandoff) error {
	changed := false
	digest, _ := scope.Digest()
	err := sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		var state, actual string
		if e := tx.QueryRowContext(ctx, `SELECT state,scope_sha256 FROM video_segment_deliveries WHERE task_id=? AND owner_user_id=? AND project_id=?`, scope.Task, owner, scope.SourceProject).Scan(&state, &actual); e != nil {
			return e
		}
		if actual != digest || state != "preparing" {
			return segmentUnknown()
		}
		if e := exportWriteOne(ctx, tx, `UPDATE video_segment_deliveries SET state='abort' WHERE task_id=? AND owner_user_id=? AND state='preparing'`, scope.Task, owner); e != nil {
			return e
		}
		changed = true
		return nil
	})
	if err != nil || !changed {
		return segmentUnknown()
	}
	receipt, err := s.Remote.Operation(ctx, owner, connection, scope, "abort")
	if err != nil {
		return err
	}
	return s.saveAborted(ctx, owner, scope, receipt)
}
func (s SegmentDeliveries) saveAborted(ctx context.Context, owner string, scope protocol.SegmentHandoff, r exporting.SegmentHandoffReceipt) error {
	if r.State != "aborted" || r.Project != "" || len(r.Nodes) > 0 || len(r.Assets) > 0 {
		return segmentUnknown()
	}
	raw, _ := json.Marshal(r)
	return sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		var state string
		var prior sql.NullString
		if e := tx.QueryRowContext(ctx, `SELECT d.state,g.receipt FROM video_segment_deliveries d JOIN video_go_segment_handoffs_v1 g ON g.task_id=d.task_id AND g.owner_user_id=d.owner_user_id WHERE d.task_id=? AND d.owner_user_id=?`, scope.Task, owner).Scan(&state, &prior); e != nil {
			return e
		}
		if state != "abort" && state != "aborted" {
			return segmentUnknown()
		}
		if prior.Valid {
			if prior.String != string(raw) {
				return segmentUnknown()
			}
			return nil
		}
		return exportWriteOne(ctx, tx, `UPDATE video_go_segment_handoffs_v1 SET receipt=? WHERE task_id=? AND owner_user_id=? AND receipt IS NULL`, string(raw), scope.Task, owner)
	})
}

func settleSegmentCancellation(ctx context.Context, tx *sql.Tx, h *OwnedVideoExport) error {
	var request exporting.Request
	if json.Unmarshal(h.frozen, &request) != nil || request.Destination == nil {
		return nil
	}
	var raw, state string
	err := tx.QueryRowContext(ctx, `SELECT d.state,g.receipt FROM video_segment_deliveries d JOIN video_go_segment_handoffs_v1 g ON g.task_id=d.task_id AND g.owner_user_id=d.owner_user_id WHERE d.task_id=? AND d.owner_user_id=?`, h.task, h.owner).Scan(&state, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var receipt exporting.SegmentHandoffReceipt
	if state != "abort" || json.Unmarshal([]byte(raw), &receipt) != nil || receipt.State != "aborted" {
		return segmentUnknown()
	}
	return exportWriteOne(ctx, tx, `UPDATE video_segment_deliveries SET state='aborted' WHERE task_id=? AND owner_user_id=? AND state='abort'`, h.task, h.owner)
}
