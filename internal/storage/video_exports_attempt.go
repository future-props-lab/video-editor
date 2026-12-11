package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type exportBinding struct {
	Kind                             string `json:",omitempty"`
	Task, Owner, Project             string
	Frozen, Snapshot, Payload        string
	PinRequest, PinDigest, PinIntent string
}
type exportEvidence struct {
	Version     int                   `json:"version"`
	Binding     exportBinding         `json:"binding"`
	Nonce       string                `json:"nonce"`
	Observation exporting.Observation `json:"observation"`
}

// SQL stores only a hash of the private journal receipt, never its raw nonce.
// The independently durable journal is required to deliver that exact receipt.
func exportObservationRecord(raw []byte, evidence exportEvidence) (string, error) {
	body, err := json.Marshal(struct {
		ReceiptSHA256 string                `json:"receipt_sha256"`
		Observation   exporting.Observation `json:"observation"`
	}{exportHash(raw), evidence.Observation})
	return string(body), err
}
func exportHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func (h *OwnedVideoExport) bound() exportBinding {
	kind := h.kind
	if kind == "render" {
		kind = ""
	}
	return exportBinding{kind, h.task, h.owner, h.project, exportHash(h.frozen), exportHash(h.snapshot), exportHash(h.payload), h.pins.RequestID, h.pins.Digest, h.pins.IntentID}
}
func (h *OwnedVideoExport) binding() (string, error) {
	raw, err := json.Marshal(h.bound())
	if err != nil {
		return "", err
	}
	return exportHash(raw), nil
}
func (h *OwnedVideoExport) checkAttempt(ctx context.Context, q query, allowed ...string) error {
	if h.nonce == "" {
		return fault.New(403, "render_owner_required", "缺少本次私有领取凭据")
	}
	var owner, project, nonce, binding, phase string
	if err := q.QueryRowContext(ctx, `SELECT owner_user_id,project_id,nonce_sha256,binding_sha256,phase FROM video_go_export_attempts_v1 WHERE task_id=?`, h.task).Scan(&owner, &project, &nonce, &binding, &phase); err != nil {
		return err
	}
	expected, err := h.binding()
	if err != nil {
		return err
	}
	if owner != h.owner || project != h.project || nonce != exportHash([]byte(h.nonce)) || binding != expected {
		return fault.New(409, "render_binding_conflict", "私有成片领取与冻结事实不符")
	}
	for _, candidate := range allowed {
		if phase == candidate {
			return nil
		}
	}
	return fault.New(409, "render_phase_conflict", "成片尝试阶段已变化，不能重发")
}
func (h *OwnedVideoExport) Check(ctx context.Context, fresh func(context.Context) error) error {
	if h == nil || h.store == nil {
		return fault.New(403, "render_owner_required", "缺少本次成片控制器")
	}
	if fresh == nil {
		return fault.New(403, "forbidden", "需要当前账号导出授权")
	}
	if err := fresh(ctx); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.checkAttempt(ctx, tx, "issued", "rendered", "publishing"); err != nil {
			return err
		}
		if err := h.checkStored(ctx, tx); err != nil {
			return err
		}
		var cancelled bool
		if err := tx.QueryRowContext(ctx, `SELECT cancel_requested FROM video_editor_tasks WHERE id=?`, h.task).Scan(&cancelled); err != nil {
			return err
		}
		if cancelled {
			return context.Canceled
		}
		return nil
	})
}
func (h *OwnedVideoExport) checkStored(ctx context.Context, q query) error {
	var owner, project, frozen, snapshot, payload, status, kind string
	var settled bool
	err := q.QueryRowContext(ctx, `SELECT d.owner_user_id,d.project_id,d.frozen,d.settled,t.snapshot_document,t.request_payload,t.status,t.kind FROM video_render_dispatches d JOIN video_editor_tasks t ON t.id=d.task_id AND t.owner_user_id=d.owner_user_id AND t.project_id=d.project_id WHERE d.task_id=?`, h.task).Scan(&owner, &project, &frozen, &settled, &snapshot, &payload, &status, &kind)
	if err != nil {
		return err
	}
	if kind != h.taskKind() || owner != h.owner || project != h.project || frozen != string(h.frozen) || snapshot != string(h.snapshot) || payload != string(h.payload) || settled || (status != "running" && status != "queued") {
		return fault.New(409, "render_binding_conflict", "成片任务与冻结领取不符")
	}
	var digest, intent, state string
	var revision sql.NullInt64
	var deleted bool
	if err = q.QueryRowContext(ctx, `SELECT change_sha256,asset_intent_id,state,resource_revision,deleted FROM video_reference_mutations WHERE owner_user_id=? AND request_id=?`, h.owner, h.pins.RequestID).Scan(&digest, &intent, &state, &revision, &deleted); err != nil {
		return err
	}
	if digest != h.pins.Digest || intent != h.pins.IntentID || state != "delivered" || !revision.Valid || revision.Int64 != 0 || deleted {
		return fault.New(409, "export_reference_scope_conflict", "冻结原件保留与领取不符")
	}
	return nil
}
func (h *OwnedVideoExport) Receipt(observation exporting.Observation) ([]byte, error) {
	if h == nil || h.nonce == "" {
		return nil, fmt.Errorf("missing private export ownership")
	}
	if err := observation.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(exportEvidence{1, h.bound(), h.nonce, observation})
}
func (s *VideoExportStore) readEvidence(ctx context.Context, raw []byte) (*OwnedVideoExport, exportEvidence, error) {
	var evidence exportEvidence
	if len(raw) > 1<<20 {
		return nil, evidence, fmt.Errorf("export observation too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&evidence) != nil || evidence.Version != 1 || len(evidence.Nonce) != 64 || evidence.Observation.Validate() != nil {
		return nil, evidence, fmt.Errorf("invalid private export observation")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, evidence, fmt.Errorf("invalid private export observation suffix")
	}
	b := evidence.Binding
	h := &OwnedVideoExport{store: s.Projects, scopes: s.scopes, owner: b.Owner, project: b.Project, task: b.Task, kind: b.Kind, nonce: evidence.Nonce, pins: retention.Prepared{Owner: b.Owner, RequestID: b.PinRequest, Digest: b.PinDigest, IntentID: b.PinIntent}}
	var frozen, snapshot, payload, change string
	if err := s.db.QueryRowContext(ctx, `SELECT d.frozen,t.snapshot_document,t.request_payload FROM video_render_dispatches d JOIN video_editor_tasks t ON t.id=d.task_id AND t.owner_user_id=d.owner_user_id AND t.project_id=d.project_id WHERE d.task_id=? AND d.owner_user_id=? AND d.project_id=?`, b.Task, b.Owner, b.Project).Scan(&frozen, &snapshot, &payload); err != nil {
		return nil, evidence, err
	}
	h.frozen = []byte(frozen)
	h.snapshot = []byte(snapshot)
	h.payload = []byte(payload)
	if h.bound() != b {
		return nil, evidence, fault.New(409, "render_binding_conflict", "私有恢复证据与原任务不符")
	}
	if err := s.db.QueryRowContext(ctx, `SELECT "change" FROM video_reference_mutations WHERE owner_user_id=? AND request_id=?`, b.Owner, b.PinRequest).Scan(&change); err != nil {
		return nil, evidence, err
	}
	if json.Unmarshal([]byte(change), &h.pins.Change) != nil {
		return nil, evidence, fmt.Errorf("invalid export pin change")
	}
	return h, evidence, nil
}
func (s *VideoExportStore) ObserveExport(ctx context.Context, raw []byte) error {
	h, evidence, err := s.readEvidence(ctx, raw)
	if err != nil {
		return err
	}
	record, err := exportObservationRecord(raw, evidence)
	if err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		// A proof grants only preservation/settlement of facts. It cannot create a
		// new OwnedExport, reset a phase, or invoke Issue after a restart.
		if err := h.checkAttempt(ctx, tx, "admitted", "issued", "rendered", "publishing", "unknown", "completed", "failed", "cancelled"); err != nil {
			return err
		}
		if err := h.checkStored(ctx, tx); err != nil {
			return err
		}
		var phase string
		var previous sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT phase,observation FROM video_go_export_attempts_v1 WHERE task_id=?`, h.task).Scan(&phase, &previous); err != nil {
			return err
		}
		if previous.Valid && previous.String == record {
			return nil
		}
		terminal := phase == "completed" || phase == "failed" || phase == "cancelled"
		rank := map[string]int{"admitted": 0, "issued": 1, "rendered": 2, "publishing": 3, "unknown": 4, "completed": 5, "failed": 5, "cancelled": 5}
		if terminal || rank[evidence.Observation.Phase] < rank[phase] {
			return fault.New(409, "render_observation_conflict", "已观察成片结果不能被旧阶段覆盖")
		}
		return exportWriteOne(ctx, tx, `UPDATE video_go_export_attempts_v1 SET phase=?,observation=?,updated_at=? WHERE task_id=? AND phase=?`, evidence.Observation.Phase, record, stamp(), h.task, phase)
	})
}
