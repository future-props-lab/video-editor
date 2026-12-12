package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
)

// VideoExportStore binds the existing business repository to the same explicit
// reference scopes declared on its Assets component. It is not another database.
type VideoExportStore struct {
	Targets            exporting.SegmentTargetPlanner
	Handoffs           exporting.SegmentHandoffs
	RequireOutputMedia bool
	previewMu          sync.Mutex
	*Projects
	scopes    *project.ExportReferenceScopes
	originals exporting.Originals
}

func NewVideoExportStore(projects *Projects, scopes *project.ExportReferenceScopes, originals exporting.Originals) *VideoExportStore {
	return &VideoExportStore{Projects: projects, scopes: scopes, originals: originals}
}
func freezeExportRequest(title string, snapshot exporting.Snapshot, input exporting.CreateInput, identity string) (exporting.Request, exporting.Preview, error) {
	preview, err := exporting.Preflight(snapshot, input.PreviewInput)
	if err != nil {
		return exporting.Request{}, preview, err
	}
	if !preview.Ready {
		return exporting.Request{}, preview, fault.New(422, "render_not_ready", "渲染预检未通过")
	}
	if preview.Fingerprint != input.Fingerprint {
		return exporting.Request{}, preview, fault.New(422, "preview_stale", "预检结果已过期")
	}
	filename := strings.Map(func(char rune) rune {
		if char < 32 {
			return -1
		}
		return char
	}, strings.ReplaceAll(title, `\`, "/"))
	filename = filepath.Base(filename + "-" + identity[:8] + ".mp4")
	files := make([]exporting.Input, 0, len(snapshot.Assets))
	for _, row := range snapshot.Assets {
		files = append(files, exporting.Input{ID: row.ID, SHA256: row.Fingerprint})
	}
	slices.SortFunc(files, func(a, b exporting.Input) int { return strings.Compare(a.ID, b.ID) })
	request := exporting.Request{Document: snapshot.Document, Preset: input.Preset, StartUS: int64(input.StartUS), EndUS: int64(input.StartUS) + preview.DurationUS, Filename: filename, Files: files}
	if err = request.Validate(); err != nil {
		return request, preview, fault.New(422, "render_not_ready", "素材摘要或成片范围不符合要求")
	}
	return request, preview, nil
}
func (s *VideoExportStore) planExport(ctx context.Context, owner, projectID, identity string, input exporting.CreateInput) (exporting.Request, exporting.Preview, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return exporting.Request{}, exporting.Preview{}, err
	}
	defer tx.Rollback()
	title, snapshot, err := exportSnapshot(ctx, tx, owner, projectID)
	if err != nil {
		return exporting.Request{}, exporting.Preview{}, err
	}
	request, preview, err := freezeExportRequest(title, snapshot, input, identity)
	if err != nil {
		return request, preview, err
	}
	return request, preview, tx.Commit()
}

// AdmitExport preserves source request-ID replay. Only a new admission with
// confirmed source outcome and physical input pins returns a live controller.
type exportPlan struct {
	request                   exporting.Request
	snapshot, payload, detail []byte
	kind                      string
}
type exportPlanner func(context.Context, exportQuery, string) (exportPlan, error)

func (s *VideoExportStore) AdmitExport(ctx context.Context, owner, projectID string, input exporting.CreateInput, fresh func(context.Context) error) (ExportTask, *OwnedVideoExport, error) {
	if err := input.Validate(); err != nil {
		return ExportTask{}, nil, err
	}
	return s.admitPlanned(ctx, owner, projectID, input.RequestID, fresh, func(ctx context.Context, q exportQuery, identity string) (exportPlan, error) {
		title, snapshot, err := exportSnapshot(ctx, q, owner, projectID)
		if err != nil {
			return exportPlan{}, err
		}
		request, preview, err := freezeExportRequest(title, snapshot, input, identity)
		if err != nil {
			return exportPlan{}, err
		}
		payload, err := json.Marshal(input)
		if err != nil {
			return exportPlan{}, err
		}
		detail, err := json.Marshal(map[string]any{"durationUs": preview.DurationUS, "frameCount": preview.Frames, "preset": input.Preset, "fingerprint": preview.Fingerprint})
		return exportPlan{request: request, snapshot: request.Document, payload: payload, detail: detail, kind: "render"}, err
	}, nil)
}
func (s *VideoExportStore) admitPlanned(ctx context.Context, owner, projectID, requestID string, fresh func(context.Context) error, planner exportPlanner, replay func(context.Context, query, ExportTask) error) (ExportTask, *OwnedVideoExport, error) {

	if fresh == nil {
		return ExportTask{}, nil, fault.New(403, "forbidden", "需要当前账号的导出授权")
	}
	if err := fresh(ctx); err != nil {
		return ExportTask{}, nil, err
	}
	if _, err := availableProject(ctx, s.db, owner, projectID); err != nil {
		return ExportTask{}, nil, err
	}
	if prior, err := scanExportTask(s.db.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, projectID, requestID)); err == nil {
		if replay != nil {
			if err = replay(ctx, s.db, prior); err != nil {
				return ExportTask{}, nil, err
			}
		}
		return prior, nil, nil
	} else {
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 404 {
			return ExportTask{}, nil, err
		}
	}
	if s.scopes == nil || s.originals == nil || s.References == nil {
		return ExportTask{}, nil, fault.New(503, "video_export_retention_unavailable", "导出原件保留未连接")
	}
	identity := uuid.NewString()
	nonceBytes := make([]byte, 32)
	if _, err := rand.Read(nonceBytes); err != nil {
		return ExportTask{}, nil, err
	}
	nonce := hex.EncodeToString(nonceBytes)
	plan, err := planner(ctx, s.db, identity)
	request := plan.request
	request.PrepareMedia = s.RequireOutputMedia && !request.Preview && len(request.Segments) == 0
	plan.request = request
	if err != nil {
		return ExportTask{}, nil, err
	}
	if err = exporting.VerifyOriginals(ctx, s.originals, owner, projectID, request.Files); err != nil {
		return ExportTask{}, nil, err
	}
	frozen, err := request.Bytes()
	if err != nil {
		return ExportTask{}, nil, err
	}
	fileHashes := make(map[string]string, len(request.Files))
	ids := make([]string, 0, len(request.Files))
	for _, file := range request.Files {
		ids = append(ids, file.ID)
		fileHashes[file.ID] = file.SHA256
	}
	// Bind the same request identity to the frozen file set and its receipt.
	change := assets.ReferenceChange{RequestID: uuid.NewString(), Kind: "export", ResourceID: identity, Expected: -1, Assets: ids}
	release, err := s.scopes.Bind(owner, projectID, change, fileHashes)
	if err != nil {
		return ExportTask{}, nil, err
	}
	defer release()
	prepared, err := s.References.Prepare(ctx, owner, change)
	if err != nil {
		s.References.AbortOnError(err, prepared)
		return ExportTask{}, nil, err
	}
	if err = fresh(ctx); err != nil {
		s.References.AbortUnused(prepared)
		return ExportTask{}, nil, err
	}
	payload, detail := plan.payload, plan.detail
	handle := &OwnedVideoExport{store: s.Projects, scopes: s.scopes, owner: owner, project: projectID, task: identity, frozen: append([]byte{}, frozen...), snapshot: append([]byte{}, plan.snapshot...), kind: plan.kind, payload: append([]byte{}, payload...), pins: prepared, nonce: nonce}
	binding, err := handle.binding()
	if err != nil {
		s.References.AbortUnused(prepared)
		return ExportTask{}, nil, err
	}
	var result ExportTask
	created := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := availableProject(ctx, tx, owner, projectID); err != nil {
			return err
		}
		prior, err := scanExportTask(tx.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, projectID, requestID))
		if err == nil {
			if replay != nil {
				if err = replay(ctx, tx, prior); err != nil {
					return err
				}
			}
			result = prior
			return nil
		}
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 404 {
			return err
		}
		latestPlan, err := planner(ctx, tx, identity)
		if err != nil {
			return err
		}
		latest := latestPlan.request
		latest.PrepareMedia = s.RequireOutputMedia && !latest.Preview && len(latest.Segments) == 0
		latestFrozen, err := latest.Bytes()
		if err != nil {
			return err
		}
		if !bytes.Equal(latestFrozen, frozen) || !bytes.Equal(latestPlan.payload, plan.payload) || !bytes.Equal(latestPlan.snapshot, plan.snapshot) || !bytes.Equal(latestPlan.detail, plan.detail) || latestPlan.kind != plan.kind {
			return fault.New(409, "render_snapshot_changed", "导出准备期间项目或原件已变化，请重新预检")
		}
		now := stamp()
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,cancel_requested,revision,created_at,updated_at) VALUES(?,?,?,?,?,'queued',0,?,?,?,0,0,?,?)`, identity, owner, projectID, requestID, plan.kind, string(payload), string(plan.snapshot), string(detail), now, now); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_render_dispatches(task_id,owner_user_id,project_id,frozen,settled,checked_at) VALUES(?,?,?,?,0,?)`, identity, owner, projectID, string(frozen), now); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO video_go_export_attempts_v1(task_id,owner_user_id,project_id,nonce_sha256,binding_sha256,phase,created_at,updated_at) VALUES(?,?,?,?,?,'admitted',?,?)`, identity, owner, projectID, exportHash([]byte(nonce)), binding, now, now); err != nil {
			return err
		}
		if err = s.References.Record(ctx, tx, prepared, 0, false); err != nil {
			return err
		}
		result, err = loadExportTask(ctx, tx, owner, projectID, identity)
		if err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			s.References.AbortUnused(prepared)
		}
		return ExportTask{}, nil, err
	}
	if !created {
		s.References.AbortUnused(prepared)
		return result, nil, nil
	}
	if err = s.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
		return result, nil, fault.New(503, "retention_unconfirmed", "成片任务已保存，导出原件保留仍待确认；请查询原任务")
	}
	return result, handle, nil
}

func (s *VideoExportStore) AdmitOwnedExport(ctx context.Context, owner, project string, input exporting.CreateInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	task, owned, err := s.AdmitExport(ctx, owner, project, input, fresh)
	if owned == nil {
		return task, nil, err
	}
	return task, owned, err
}
