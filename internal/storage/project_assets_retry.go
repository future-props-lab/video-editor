package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/google/uuid"
)

type retryEvidence struct {
	Version  int                     `json:"version"`
	Plan     projectassets.MediaPlan `json:"plan"`
	Nonce    string                  `json:"nonce"`
	Expected int64                   `json:"expected_revision"`
}
type preparedMediaRetry struct {
	store       *ProjectAssetIntakes
	evidence    retryEvidence
	raw, frozen []byte
	mu          sync.Mutex
	attempted   bool
}

func (*preparedMediaRetry) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("live media retry admission is private")
}
func (p *preparedMediaRetry) Plan() projectassets.MediaPlan { return p.evidence.Plan }
func (p *preparedMediaRetry) Receipt() []byte               { return append([]byte{}, p.raw...) }
func mediaPending(ctx context.Context, q mediaActivityQuery, owner, project, asset string) (*projectassets.MediaPending, error) {
	blockers, err := mediaActivity(ctx, q, owner, project, asset)
	if err != nil {
		return nil, err
	}
	if len(blockers) == 0 {
		return nil, nil
	}
	first := blockers[0]
	if first.AssetID == "" {
		return nil, fault.New(409, "media_binding_unknown", "已有任务素材归属未确认，保留后核对")
	}
	return &projectassets.MediaPending{TaskID: first.TaskID, Status: first.Status, Phase: first.ControllerPhase, Native: first.Native}, nil
}
func (s *ProjectAssetIntakes) MediaPending(ctx context.Context, owner, project, asset string) (*projectassets.MediaPending, error) {
	var id string
	if err := s.db.QueryRowContext(ctx, `SELECT asset_id FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, project, asset).Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return nil, fault.New(404, "not_found", "素材不存在")
		}
		return nil, err
	}
	return mediaPending(ctx, s.db, owner, project, asset)
}
func (s *ProjectAssetIntakes) PrepareMediaRetry(ctx context.Context, owner, project string, fact projectassets.OriginalFact, fresh func(context.Context) error) (projectassets.PreparedMediaRetry, error) {
	if fresh == nil {
		return nil, fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	if err := fresh(ctx); err != nil {
		return nil, err
	}
	if err := fact.Description.Validate(); err != nil {
		return nil, err
	}
	if fact.Original.OriginalFilename != fact.Description.Filename || fact.Original.MIME != fact.Description.MIMEType || fact.Original.ByteSize != fact.Description.ByteSize {
		return nil, fault.New(409, "media_binding_conflict", "原件描述与冻结事实不符")
	}
	if _, err := load(ctx, s.db, owner, project); err != nil {
		return nil, err
	}
	var revision int64
	if err := s.db.QueryRowContext(ctx, `SELECT revision FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, fact.Original.ID, project).Scan(&revision); err != nil {
		return nil, err
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	plan := projectassets.MediaPlan{ID: uuid.NewString(), Owner: owner, Project: project, Descriptor: projectassets.MediaDescriptor{AssetID: fact.Original.ID, Filename: fact.Description.Filename, MIME: fact.Description.MIMEType, Kind: fact.Original.Kind, SHA256: fact.Description.ContentSHA256, ByteSize: fact.Description.ByteSize}}
	frozen, err := plan.Bytes()
	if err != nil {
		return nil, err
	}
	evidence := retryEvidence{1, plan, hex.EncodeToString(nonce), revision}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	return &preparedMediaRetry{store: s, evidence: evidence, raw: raw, frozen: frozen}, nil
}
func (p *preparedMediaRetry) Commit(ctx context.Context, fresh func(context.Context) error) (projectassets.OwnedMedia, *projectassets.MediaPending, error) {
	if fresh == nil {
		return nil, nil, fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	if err := fresh(ctx); err != nil {
		return nil, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.attempted {
		return nil, nil, fault.New(409, "media_retry_already_attempted", "重试准入已尝试，需核对原结果")
	}
	p.attempted = true
	plan := p.evidence.Plan
	var pending *projectassets.MediaPending
	err := sqlite.Transaction(ctx, p.store.db, func(tx *sql.Tx) error {
		var err error
		pending, err = mediaPending(ctx, tx, plan.Owner, plan.Project, plan.Descriptor.AssetID)
		if err != nil || pending != nil {
			return err
		}
		var revision int64
		if err = tx.QueryRowContext(ctx, `SELECT revision FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, plan.Descriptor.AssetID, plan.Project).Scan(&revision); err != nil {
			return err
		}
		if revision != p.evidence.Expected {
			return fault.Revision(p.evidence.Expected, revision, nil)
		}
		now := stamp()
		payload, _ := json.Marshal(map[string]string{"assetId": plan.Descriptor.AssetID})
		if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET processing_status='queued',error=NULL,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND revision=?`, now, plan.Descriptor.AssetID, plan.Project, revision); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,cancel_requested,revision,created_at,updated_at) VALUES(?,?,?,?,'media','queued',0,?,'{}','{}',0,0,?,?)`, plan.ID, plan.Owner, plan.Project, "media-retry-"+plan.ID, string(payload), now, now); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_media_dispatches(task_id,owner_user_id,project_id,asset_id,historical,checked_at) VALUES(?,?,?,?,0,?)`, plan.ID, plan.Owner, plan.Project, plan.Descriptor.AssetID, now); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `INSERT INTO video_go_media_attempts_v1(task_id,intake_id,nonce_sha256,binding_sha256,phase,frozen,created_at,updated_at) VALUES(?,NULL,?,?,'reserved',?,?,?)`, plan.ID, assetIntakeHash([]byte(p.evidence.Nonce)), assetIntakeHash(p.frozen), string(p.frozen), now, now)
	})
	if err != nil {
		var commit *sqlite.CommitError
		if errors.As(err, &commit) {
			err = projectassets.PreserveMediaUncertainty(err)
		}
		return nil, nil, err
	}
	if pending != nil {
		return nil, pending, nil
	}
	return &OwnedProjectMedia{store: p.store, plan: plan, nonce: p.evidence.Nonce, frozen: p.frozen}, nil, nil
}
func (s *ProjectAssetIntakes) RecoverMediaRetry(ctx context.Context, raw []byte) error {
	if len(raw) > 1<<20 {
		return fault.New(409, "media_retry_invalid", "重试私有回执超过容量")
	}
	var evidence retryEvidence
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&evidence) != nil || evidence.Version != 1 || len(evidence.Nonce) != 64 || evidence.Expected < 0 || evidence.Plan.IntakeID != "" {
		return fault.New(409, "media_retry_invalid", "重试私有回执无效")
	}
	if decoded, err := hex.DecodeString(evidence.Nonce); err != nil || len(decoded) != 32 {
		return fault.New(409, "media_retry_invalid", "重试凭据无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return fault.New(409, "media_retry_invalid", "重试私有回执有多余内容")
	}
	frozen, err := evidence.Plan.Bytes()
	if err != nil {
		return err
	}
	var phase string
	err = s.db.QueryRowContext(ctx, `SELECT phase FROM video_go_media_attempts_v1 WHERE task_id=?`, evidence.Plan.ID).Scan(&phase)
	if err == sql.ErrNoRows {
		var exists bool
		if err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_tasks WHERE id=?)`, evidence.Plan.ID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fault.New(409, "media_binding_unknown", "已有任务缺少本次原生领取，未收养")
		}
		return nil
	}
	if err != nil {
		return err
	}
	h := &OwnedProjectMedia{store: s, plan: evidence.Plan, nonce: evidence.Nonce, frozen: frozen}
	if err = h.check(ctx, s.db, phase); err != nil {
		return err
	}
	if phase != "reserved" {
		switch phase {
		case "issued", "observed", "unknown", "completed", "failed", "cancelled":
			return nil
		default:
			return projectassets.PreserveMediaUncertainty(fault.New(409, "media_phase_unknown", "已有重试阶段未知"))
		}
	}
	return mediaObservedTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return cancelUnissuedRegisteredMedia(ctx, tx, s, mediaAdmission{Plan: evidence.Plan, Nonce: evidence.Nonce})
	})
}
