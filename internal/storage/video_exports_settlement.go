package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/google/uuid"
)

func exportStage(h *OwnedVideoExport, o exporting.Observation) (exporting.StageRequest, error) {
	var request exporting.Request
	if json.Unmarshal(h.frozen, &request) != nil {
		return exporting.StageRequest{}, fault.New(409, "render_binding_conflict", "冻结成片请求无效")
	}
	return exporting.StageRequest{Owner: h.owner, Project: h.project, RequestID: strings.ReplaceAll(h.task, "-", ""), Filename: request.Filename, MIME: request.MIME(), SHA256: o.Output.SHA256, ByteSize: o.Output.ByteSize}, nil
}

// SettleObservedExport is deliberately not a resume-execution operation. It may
// deliver an already observed terminal outcome; it never reconstructs Issue.
func (s *VideoExportStore) SettleObservedExport(ctx context.Context, raw []byte, publications exporting.PublicationRepository) (ExportTask, error) {
	h, evidence, err := s.readEvidence(ctx, raw)
	if err != nil {
		return ExportTask{}, err
	}
	record, err := exportObservationRecord(raw, evidence)
	if err != nil {
		return ExportTask{}, err
	}
	o := evidence.Observation
	if o.Phase != "completed" && o.Phase != "failed" && o.Phase != "cancelled" {
		return ExportTask{}, fault.New(409, "render_outcome_unknown", "成片结果尚未确认，保留原任务供核对")
	}
	// A completed private note is insufficient: recover the application's actual
	// immutable asset publication receipt before preparing source settlement.
	if o.Cache {
		var request exporting.Request
		if h.taskKind() != "preview_render" || json.Unmarshal(h.frozen, &request) != nil || !request.Preview || o.Phase != "completed" {
			return ExportTask{}, fault.New(409, "preview_receipt_invalid", "预览观察范围无效")
		}
	}
	if len(o.Segments) > 0 {
		var request exporting.Request
		if h.taskKind() != "segment_export" || json.Unmarshal(h.frozen, &request) != nil || len(request.Segments) != len(o.Segments) {
			return ExportTask{}, fault.New(409, "segment_receipt_invalid", "分段观察范围无效")
		}
		if request.Destination != nil {
			if o.Handoff == nil {
				return ExportTask{}, segmentUnknown()
			}
			var receipt string
			if err = s.db.QueryRowContext(ctx, `SELECT receipt FROM video_go_segment_handoffs_v1 WHERE task_id=? AND owner_user_id=?`, h.task, h.owner).Scan(&receipt); err != nil {
				return ExportTask{}, err
			}
			actual, _ := json.Marshal(o.Handoff)
			if receipt != string(actual) {
				return ExportTask{}, segmentUnknown()
			}
		} else if o.Handoff != nil {
			return ExportTask{}, segmentUnknown()
		}
		repo, ok := publications.(exporting.SegmentPublicationReceipts)
		if !ok {
			return ExportTask{}, fault.New(503, "segment_publication_unavailable", "分段回执未连接")
		}
		var outputs struct {
			Segments []exporting.SegmentOutput `json:"segments"`
		}
		if json.Unmarshal(o.Output.Probe, &outputs) != nil {
			return ExportTask{}, fault.New(409, "segment_receipt_invalid", "分段描述无效")
		}
		previous, err := repo.PriorSegments(ctx, h.owner, h.project, h.task, outputs.Segments)
		if err != nil {
			return ExportTask{}, err
		}
		a, _ := json.Marshal(previous)
		b, _ := json.Marshal(o.Segments)
		if previous == nil || string(a) != string(b) {
			return ExportTask{}, fault.New(409, "segment_publication_unconfirmed", "分段原件发布回执未确认")
		}
	}
	if o.Phase == "completed" && !o.Cache && len(o.Segments) == 0 {
		if publications == nil {
			return ExportTask{}, fault.New(503, "video_output_publication_unavailable", "成片发布回执未连接")
		}
		scope, err := exportStage(h, o)
		if err != nil {
			return ExportTask{}, err
		}
		prior, err := s.priorObservedPublication(ctx, h, scope, publications)
		if err != nil {
			return ExportTask{}, err
		}
		if prior == nil || *prior != *o.Published {
			return ExportTask{}, fault.New(409, "render_publication_unconfirmed", "成片原件发布回执未确认")
		}
	}
	var phase string
	var observed sql.NullString
	if err = s.db.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_export_attempts_v1 WHERE task_id=?`, h.task).Scan(&phase, &observed); err != nil {
		return ExportTask{}, err
	}
	if phase == "settled" {
		if err = h.checkAttempt(ctx, s.db, "settled"); err != nil {
			return ExportTask{}, err
		}
		if !observed.Valid || observed.String != record {
			return ExportTask{}, fault.New(409, "render_outcome_conflict", "原成片结果已经确定")
		}
		if err = s.deliverSettledExport(ctx, h); err != nil {
			return ExportTask{}, err
		}
		return s.ExportTask(ctx, h.owner, h.project, h.task)
	}
	if err = s.ObserveExport(ctx, raw); err != nil {
		return ExportTask{}, err
	}
	if s.scopes == nil || s.References == nil {
		return ExportTask{}, fault.New(503, "video_export_retention_unavailable", "成片原件保留未连接")
	}
	// Release the export pin as a new, source-owned revision. Its marker joins
	// task + dispatch + private outcome in the same original Video transaction.
	prepared, release, err := s.prepareExportRelease(ctx, h)
	if err != nil {
		return ExportTask{}, err
	}
	defer release()
	var result ExportTask
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := h.checkAttempt(ctx, tx, o.Phase); err != nil {
			return err
		}
		if err := h.checkStored(ctx, tx); err != nil {
			return err
		}
		var observation string
		if err := tx.QueryRowContext(ctx, `SELECT observation FROM video_go_export_attempts_v1 WHERE task_id=?`, h.task).Scan(&observation); err != nil {
			return err
		}
		if observation != record {
			return fault.New(409, "render_outcome_conflict", "成片观察结果已变化")
		}
		task, err := loadExportTask(ctx, tx, h.owner, h.project, h.task)
		if err != nil {
			return err
		}
		var detail map[string]json.RawMessage
		if json.Unmarshal(task.Detail, &detail) != nil {
			return fault.New(409, "render_receipt_invalid", "原任务结果无效")
		}
		if h.taskKind() == "asset_bake" && o.Published != nil {
			var payload map[string]json.RawMessage
			if json.Unmarshal(h.payload, &payload) != nil {
				return fault.New(409, "bake_receipt_invalid", "烘焙回执参数无效")
			}
			detail["effects"] = payload["effects"]
		}
		detail["nativeOutput"], err = json.Marshal(o.Output)
		if err != nil {
			return err
		}
		if o.Published != nil {
			detail["probe"] = append(json.RawMessage{}, o.Output.Probe...)
			detail["outputFilename"], err = json.Marshal(o.Published.OriginalFilename)
			if err != nil {
				return err
			}
		}
		body, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		var output, errorText any
		progress := task.Progress
		if len(o.Segments) > 0 {
			progress = 100
			if err = settleNativeSegments(ctx, tx, h, o, detail); err != nil {
				return err
			}
			body, err = json.Marshal(detail)
			if err != nil {
				return err
			}
		}
		if o.Cache {
			progress = 100
		}
		if o.Published != nil {
			output = o.Published.ID
			progress = 100
		}
		if o.Problem != "" {
			errorText = o.Problem
		}
		if o.Phase == "cancelled" {
			if err = settleSegmentCancellation(ctx, tx, h); err != nil {
				return err
			}
		}
		now := stamp()
		if err = recordVideoExportMetadata(ctx, tx, h, o, now); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `UPDATE video_editor_tasks SET status=?,progress=?,output_asset_id=?,error=?,result_detail=?,revision=revision+1,finished_at=?,updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND status IN ('queued','running') AND revision=?`, o.Phase, progress, output, errorText, string(body), now, now, h.task, h.owner, h.project, task.Revision); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `UPDATE video_render_dispatches SET settled=1,checked_at=? WHERE task_id=? AND owner_user_id=? AND project_id=? AND settled=0`, now, h.task, h.owner, h.project); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `UPDATE video_go_export_attempts_v1 SET phase='settled',updated_at=? WHERE task_id=? AND phase=? AND observation=?`, now, h.task, o.Phase, record); err != nil {
			return err
		}
		if err = s.References.Record(ctx, tx, prepared, 1, true); err != nil {
			return err
		}
		result, err = loadExportTask(ctx, tx, h.owner, h.project, h.task)
		return err
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			s.abort(prepared)
		}
		return ExportTask{}, err
	}
	if err = s.References.Deliver(ctx, h.owner, prepared.RequestID); err != nil {
		return result, fault.New(503, "retention_unconfirmed", "成片结果已保存，原件保留释放仍待确认")
	}
	return result, nil
}

func (s *VideoExportStore) RequestExportCancel(ctx context.Context, owner, project, task string, fresh func(context.Context) error) (ExportTask, error) {
	if fresh == nil {
		return ExportTask{}, fault.New(403, "forbidden", "需要当前账号取消授权")
	}
	if err := fresh(ctx); err != nil {
		return ExportTask{}, err
	}
	var result ExportTask
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := loadExportTask(ctx, tx, owner, project, task)
		if err != nil {
			return err
		}
		if current.Status != "queued" && current.Status != "running" {
			result = current
			return nil
		}
		// Imported or old dispatches have no native manager authority. This method
		// records intent only for a private native attempt, never claims execution.
		var native bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_go_export_attempts_v1 WHERE task_id=? AND owner_user_id=? AND project_id=?)`, task, owner, project).Scan(&native); err != nil {
			return err
		}
		if !native {
			return fault.New(409, "render_owner_unavailable", "原导出控制器未连接，保留任务供核对")
		}
		if err = exportWriteOne(ctx, tx, `UPDATE video_editor_tasks SET cancel_requested=1,revision=revision+1,updated_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND revision=? AND status IN ('queued','running')`, stamp(), task, owner, project, current.Revision); err != nil {
			return err
		}
		result, err = loadExportTask(ctx, tx, owner, project, task)
		return err
	})
	return result, err
}

func (s *VideoExportStore) prepareExportRelease(ctx context.Context, h *OwnedVideoExport) (retention.Prepared, func(), error) {
	for attempt := 0; attempt < 128; attempt++ {
		request := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("video-export-settlement:%s:%s:%d", h.owner, h.task, attempt))).String()
		var state string
		var revision sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT state,resource_revision FROM video_reference_mutations WHERE owner_user_id=? AND request_id=?`, h.owner, request).Scan(&state, &revision)
		if err != nil && err != sql.ErrNoRows {
			return retention.Prepared{}, nil, err
		}
		if err == nil && state == "abort" {
			if err = s.References.Deliver(ctx, h.owner, request); err != nil {
				return retention.Prepared{}, nil, err
			}
			state = "delivered"
		}
		if err == nil && state == "delivered" && !revision.Valid {
			continue
		}
		change := assets.ReferenceChange{RequestID: request, Kind: "export", ResourceID: h.task, Expected: 0, Assets: []string{}}
		release, err := s.scopes.Bind(h.owner, h.project, change, map[string]string{})
		if err != nil {
			return retention.Prepared{}, nil, err
		}
		prepared, err := s.References.Prepare(ctx, h.owner, change)
		if err != nil {
			release()
			return prepared, nil, err
		}
		return prepared, release, nil
	}
	return retention.Prepared{}, nil, fault.New(409, "retention_attempt_limit", "成片结算尝试过多，请核对原件保留回执")
}

func (s *VideoExportStore) deliverSettledExport(ctx context.Context, h *OwnedVideoExport) error {
	if s.References == nil {
		return fault.New(503, "video_export_retention_unavailable", "原件保留回执未连接")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT request_id FROM video_reference_mutations WHERE owner_user_id=? AND resource_revision=1 AND deleted=1 AND state='commit' AND json_extract("change",'$.kind')='export' AND json_extract("change",'$.resource_id')=?`, h.owner, h.task)
	if err != nil {
		return err
	}
	requests := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		requests = append(requests, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, request := range requests {
		if err = s.References.Deliver(ctx, h.owner, request); err != nil {
			return err
		}
	}
	return nil
}
