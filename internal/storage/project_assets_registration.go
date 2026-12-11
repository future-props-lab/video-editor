package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/google/uuid"
)

type mediaAdmission struct {
	Plan  projectassets.MediaPlan `json:"plan"`
	Nonce string                  `json:"nonce"`
}
type registrationEvidence struct {
	Intake intakeEvidence   `json:"intake"`
	Media  []mediaAdmission `json:"media"`
}
type MediaRegistration struct {
	parent    *OwnedProjectIntake
	evidence  registrationEvidence
	raw       []byte
	mu        sync.Mutex
	attempted bool
}

func (*MediaRegistration) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("live media registration is private")
}
func (r *MediaRegistration) Receipt() []byte { return append([]byte{}, r.raw...) }

// PrepareRegistration creates private, journalable media admission proofs. They
// grant no execution until the original metadata/tasks transaction acknowledges.
func (h *OwnedProjectIntake) PrepareRegistration(ctx context.Context, observation projectassets.IntakeObservation) (*MediaRegistration, error) {
	if h == nil || h.store == nil {
		return nil, fault.New(403, "intake_owner_required", "缺少本次素材登记权")
	}
	if observation.Phase != "published" || observation.Validate(h.plan) != nil {
		return nil, fault.New(409, "intake_publication_unconfirmed", "只有确认出版的原件可以登记处理")
	}
	if err := h.check(ctx, h.store.db, "published"); err != nil {
		return nil, err
	}
	intake := intakeEvidence{1, h.plan, h.nonce, observation}
	evidence := registrationEvidence{Intake: intake, Media: []mediaAdmission{}}
	for _, fact := range observation.Originals {
		nonce := make([]byte, 32)
		if _, err := rand.Read(nonce); err != nil {
			return nil, err
		}
		plan := projectassets.MediaPlan{ID: uuid.NewString(), Owner: h.plan.Owner, Project: h.plan.Project, IntakeID: h.plan.ID, Descriptor: projectassets.MediaDescriptor{AssetID: fact.Original.ID, Filename: fact.Description.Filename, MIME: fact.Description.MIMEType, Kind: fact.Original.Kind, SHA256: fact.Description.ContentSHA256, ByteSize: fact.Description.ByteSize}}
		if _, err := plan.Bytes(); err != nil {
			return nil, err
		}
		evidence.Media = append(evidence.Media, mediaAdmission{plan, hex.EncodeToString(nonce)})
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, fault.New(413, "intake_observation_too_large", "素材登记观察超过容量")
	}
	var immutable registrationEvidence
	if err = json.Unmarshal(raw, &immutable); err != nil {
		return nil, err
	}
	return &MediaRegistration{parent: h, evidence: immutable, raw: raw}, nil
}
func verifyRegistrationOriginals(ctx context.Context, evidence registrationEvidence, reader ProjectAssetReceiptReader, originals projectassets.OriginalReader) error {
	scope, err := evidence.Intake.Plan.Publication()
	if err != nil {
		return err
	}
	if reader == nil || originals == nil {
		return fault.New(503, "assets_unavailable", "原件出版核对端口未连接")
	}
	accepted, err := reader.Prior(ctx, scope)
	if err != nil {
		return err
	}
	expected := make([]projectassets.Original, 0, len(evidence.Intake.Observation.Originals))
	for _, fact := range evidence.Intake.Observation.Originals {
		expected = append(expected, fact.Original)
	}
	if !reflect.DeepEqual(accepted, expected) {
		return fault.New(409, "asset_publication_unconfirmed", "原件出版回执与登记观察不符")
	}
	for _, fact := range evidence.Intake.Observation.Originals {
		file, err := projectassets.ReadVerifiedOriginal(ctx, originals, scope.Owner, scope.Project, fact)
		if err != nil {
			return err
		}
		if err = file.Close(); err != nil {
			return err
		}
	}
	return nil
}

// Register commits source intake, metadata, tasks, dispatches and native claims
// together. Only this live registration's newly created tasks return handles.
func (r *MediaRegistration) Register(ctx context.Context, reader ProjectAssetReceiptReader, originals projectassets.OriginalReader, fresh func(context.Context) error) ([]*OwnedProjectMedia, error) {
	if fresh == nil {
		return nil, fault.New(403, "intake_owner_required", "需要当前账号的素材登记授权")
	}
	if err := fresh(ctx); err != nil {
		return nil, err
	}
	return r.register(ctx, reader, originals, true, fresh)
}
func (r *MediaRegistration) register(ctx context.Context, reader ProjectAssetReceiptReader, originals projectassets.OriginalReader, live bool, fresh func(context.Context) error) ([]*OwnedProjectMedia, error) {
	if r == nil || r.parent == nil {
		return nil, fault.New(403, "intake_owner_required", "缺少本次素材登记权")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attempted {
		return nil, fault.New(409, "intake_already_registered", "素材登记已尝试，需核对原结果")
	}
	r.attempted = true
	if err := verifyRegistrationOriginals(ctx, r.evidence, reader, originals); err != nil {
		return nil, err
	}
	if fresh != nil {
		if err := fresh(ctx); err != nil {
			return nil, err
		}
	}
	h := r.parent
	handles := []*OwnedProjectMedia{}
	err := sqlite.Transaction(ctx, h.store.db, func(tx *sql.Tx) error {
		if err := h.check(ctx, tx, "published"); err != nil {
			return err
		}
		if _, err := load(ctx, tx, h.plan.Owner, h.plan.Project); err != nil {
			return err
		}
		for _, admission := range r.evidence.Media {
			plan := admission.Plan
			var project string
			err := tx.QueryRowContext(ctx, `SELECT project_id FROM video_editor_asset_metadata WHERE asset_id=?`, plan.Descriptor.AssetID).Scan(&project)
			if err == nil {
				if project != plan.Project {
					return fault.New(409, "asset_scope_conflict", "原件元数据已属于其他项目")
				}
				if !live {
					if err := cancelUnissuedRegisteredMedia(ctx, tx, h.store, admission); err != nil {
						return err
					}
				}
				continue
			}
			if err != sql.ErrNoRows {
				return err
			}
			now := stamp()
			frozen, err := plan.Bytes()
			if err != nil {
				return err
			}
			payload, err := json.Marshal(map[string]string{"assetId": plan.Descriptor.AssetID})
			if err != nil {
				return err
			}
			processing, status, phase := "queued", "queued", "reserved"
			var problem, finished any
			if !live {
				processing, status, phase = "failed", "cancelled", "cancelled"
				problem = "服务重启前未开始处理，原件已保留，请显式重试"
				finished = now
			}
			if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,error,revision,created_at,updated_at) VALUES(?,?,?,'{}','','{}',?,0,?,?)`, plan.Descriptor.AssetID, plan.Project, processing, problem, now, now); err != nil {
				return err
			}
			if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,error,cancel_requested,revision,created_at,updated_at,finished_at) VALUES(?,?,?,?,'media',?,0,?,'{}','{}',?,0,0,?,?,?)`, plan.ID, plan.Owner, plan.Project, "media-"+plan.Descriptor.AssetID, status, string(payload), problem, now, now, finished); err != nil {
				return err
			}
			if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_media_dispatches(task_id,owner_user_id,project_id,asset_id,historical,checked_at) VALUES(?,?,?,?,0,?)`, plan.ID, plan.Owner, plan.Project, plan.Descriptor.AssetID, now); err != nil {
				return err
			}
			if err = projectAssetWriteOne(ctx, tx, `INSERT INTO video_go_media_attempts_v1(task_id,intake_id,nonce_sha256,binding_sha256,phase,frozen,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, plan.ID, plan.IntakeID, assetIntakeHash([]byte(admission.Nonce)), assetIntakeHash(frozen), phase, string(frozen), now, now); err != nil {
				return err
			}
			if live {
				handles = append(handles, &OwnedProjectMedia{store: h.store, plan: plan, nonce: admission.Nonce, frozen: frozen})
			}
		}
		if err := projectAssetWriteOne(ctx, tx, `UPDATE video_asset_intakes SET state='settled',assertion='',checked_at=? WHERE id=? AND owner_user_id=? AND project_id=? AND state='pending'`, stamp(), h.plan.ID, h.plan.Owner, h.plan.Project); err != nil {
			return err
		}
		// Hash only: raw intake/media nonces remain exclusively in the private
		// registration journal, including a lost COMMIT acknowledgement.
		record, err := json.Marshal(map[string]any{"receipt_sha256": assetIntakeHash(r.raw), "observation": r.evidence.Intake.Observation})
		if err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `UPDATE video_go_asset_intakes_v1 SET phase='registered',observation=?,updated_at=? WHERE intake_id=? AND phase='published'`, string(record), stamp(), h.plan.ID)
	})
	if err != nil {
		var commit *sqlite.CommitError
		if errors.As(err, &commit) {
			err = &projectassets.IntakeIssueUnknown{Cause: err}
		}
		return nil, err
	}
	return handles, nil
}
