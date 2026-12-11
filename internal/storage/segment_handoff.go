package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type SegmentDeliveries struct {
	Store  *VideoExportStore
	Remote exporting.SegmentRemote
}

func segmentUnknown() error {
	return fault.New(409, "render_outcome_unknown", "分段原件已保留，视觉交接尚待原任务回执核对，未重放写入")
}
func segmentScope(project, task string, request exporting.Request, outputs []exporting.PublishedSegment) (protocol.SegmentHandoff, protocol.SegmentManifest, error) {
	var scope protocol.SegmentHandoff
	manifest := protocol.SegmentManifest{Files: []protocol.SegmentDescription{}, Labels: []string{}}
	if request.Destination == nil || len(outputs) != len(request.Segments) {
		return scope, manifest, segmentUnknown()
	}
	manifest.Target = &request.Destination.Target
	for i, o := range outputs {
		manifest.Files = append(manifest.Files, protocol.SegmentDescription{Filename: o.Asset.OriginalFilename, MIME: o.Asset.MIME, Bytes: o.Asset.ByteSize, SHA: o.SHA})
		manifest.Labels = append(manifest.Labels, request.Segments[i].Label)
	}
	digest, e := manifest.Digest()
	if e != nil {
		return scope, manifest, e
	}
	scope = protocol.SegmentHandoff{SourceProject: project, Task: task, ManifestSHA: digest, Target: request.Destination.Target}
	return scope, manifest, scope.Validate()
}
func (s SegmentDeliveries) ensure(ctx context.Context, owner, project, task string, request exporting.Request, scope protocol.SegmentHandoff, manifest protocol.SegmentManifest, fresh func(context.Context) error) (bool, error) {
	if e := assetFresh(ctx, fresh); e != nil {
		return false, e
	}
	digest, e := scope.Digest()
	if e != nil {
		return false, e
	}
	created := false
	scopeJSON, _ := json.Marshal(scope)
	manifestJSON, _ := json.Marshal(manifest)
	err := sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		var frozen string
		var cancelled bool
		var state string
		if e := tx.QueryRowContext(ctx, `SELECT d.frozen,t.cancel_requested,t.status FROM video_render_dispatches d JOIN video_editor_tasks t ON t.id=d.task_id WHERE t.id=? AND t.owner_user_id=? AND t.project_id=? AND t.kind='segment_export'`, task, owner, project).Scan(&frozen, &cancelled, &state); e != nil {
			return e
		}
		expected, _ := request.Bytes()
		if frozen != string(expected) || cancelled || state != "running" {
			return segmentUnknown()
		}
		var priorScope, priorManifest, connection string
		e := tx.QueryRowContext(ctx, `SELECT scope,manifest,connection_id FROM video_go_segment_handoffs_v1 WHERE task_id=? AND owner_user_id=?`, task, owner).Scan(&priorScope, &priorManifest, &connection)
		if e == nil {
			if priorScope != string(scopeJSON) || priorManifest != string(manifestJSON) || connection != request.Destination.Connection {
				return segmentUnknown()
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		if e = exportWriteOne(ctx, tx, `INSERT INTO video_segment_deliveries(task_id,owner_user_id,project_id,scope_sha256,state) VALUES(?,?,?,?,'preparing')`, task, owner, project, digest); e != nil {
			return e
		}
		created = true
		return exportWriteOne(ctx, tx, `INSERT INTO video_go_segment_handoffs_v1(task_id,owner_user_id,connection_id,scope,manifest) VALUES(?,?,?,?,?)`, task, owner, request.Destination.Connection, string(scopeJSON), string(manifestJSON))
	})
	return created && err == nil, err
}
func validSegmentHandoff(receipt exporting.SegmentHandoffReceipt, scope protocol.SegmentHandoff, count int) error {
	if receipt.State != "published" || receipt.Project != scope.Target.Project || len(receipt.Nodes) != count || len(receipt.Assets) != count {
		return segmentUnknown()
	}
	nodes, assets := map[string]bool{}, map[string]bool{}
	for i, n := range receipt.Nodes {
		a := receipt.Assets[i]
		if n == "" || a == "" || len(n) > 128 || len(a) > 128 || nodes[n] || assets[a] {
			return segmentUnknown()
		}
		nodes[n], assets[a] = true, true
	}
	return nil
}
func (s SegmentDeliveries) saveReceipt(ctx context.Context, owner string, scope protocol.SegmentHandoff, count int, receipt exporting.SegmentHandoffReceipt) error {
	if e := validSegmentHandoff(receipt, scope, count); e != nil {
		return e
	}
	raw, _ := json.Marshal(receipt)
	digest, _ := scope.Digest()
	return sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		var state, actual string
		var prior sql.NullString
		if e := tx.QueryRowContext(ctx, `SELECT d.state,d.scope_sha256,g.receipt FROM video_segment_deliveries d JOIN video_go_segment_handoffs_v1 g ON g.task_id=d.task_id AND g.owner_user_id=d.owner_user_id WHERE d.task_id=? AND d.owner_user_id=?`, scope.Task, owner).Scan(&state, &actual, &prior); e != nil {
			return e
		}
		if actual != digest || (state != "commit" && state != "published") {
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
func (s SegmentDeliveries) Deliver(ctx context.Context, owner, project, task string, request exporting.Request, outputs []exporting.PublishedSegment, fresh func(context.Context) error) (result *exporting.SegmentHandoffReceipt, problem error) {
	scope, manifest, e := segmentScope(project, task, request, outputs)
	if e != nil {
		return nil, e
	}
	created, e := s.ensure(ctx, owner, project, task, request, scope, manifest, fresh)
	if e != nil {
		return nil, e
	}
	if !created {
		return s.Reconcile(ctx, owner, project, task, request, outputs)
	}
	defer func() {
		if problem != nil && (errors.Is(problem, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if e := s.abortLive(cleanup, owner, request.Destination.Connection, scope); e == nil {
				problem = exporting.ErrSegmentAborted
			}
		}
	}()
	// A durable decision or earlier preparation cannot acquire new execution.
	var state string
	if e = s.Store.db.QueryRowContext(ctx, `SELECT state FROM video_segment_deliveries WHERE task_id=? AND owner_user_id=?`, task, owner).Scan(&state); e != nil {
		return nil, e
	}
	if state != "preparing" {
		return s.Reconcile(ctx, owner, project, task, request, outputs)
	}
	for i, o := range outputs {
		if e = assetFresh(ctx, fresh); e != nil {
			return nil, e
		}
		input := exporting.Input{ID: o.Asset.ID, SHA256: o.SHA}
		if _, e = exporting.CopyOriginal(ctx, s.Store.originals, owner, project, input, nil, exporting.MaxInputBytes); e != nil {
			return nil, e
		}
		file, _, err := s.Store.originals.Content(ctx, owner, o.Asset.ID)
		if err != nil {
			return nil, err
		}
		e = s.Remote.Stage(ctx, owner, request.Destination.Connection, scope, manifest, i, file, fresh)
		file.Close()
		if e != nil {
			return nil, e
		}
	}
	if e = assetFresh(ctx, fresh); e != nil {
		return nil, e
	}
	prepared, e := s.Remote.Operation(ctx, owner, request.Destination.Connection, scope, "prepare")
	if e != nil {
		return nil, e
	}
	if prepared.State != "prepared" {
		return nil, segmentUnknown()
	}
	if e = assetFresh(ctx, fresh); e != nil {
		return nil, e
	}
	e = sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		var cancelled bool
		var status string
		if e := tx.QueryRowContext(ctx, `SELECT cancel_requested,status FROM video_editor_tasks WHERE id=? AND owner_user_id=? AND project_id=?`, task, owner, project).Scan(&cancelled, &status); e != nil {
			return e
		}
		if cancelled || status != "running" {
			return segmentUnknown()
		}
		return exportWriteOne(ctx, tx, `UPDATE video_segment_deliveries SET state='commit' WHERE task_id=? AND owner_user_id=? AND state='preparing'`, task, owner)
	})
	if e != nil {
		return nil, e
	}
	if e = assetFresh(ctx, fresh); e != nil {
		return nil, e
	}
	receipt, e := s.Remote.Operation(ctx, owner, request.Destination.Connection, scope, "commit")
	if e != nil {
		return s.Reconcile(ctx, owner, project, task, request, outputs)
	}
	if e = s.saveReceipt(ctx, owner, scope, len(outputs), receipt); e != nil {
		return nil, e
	}
	return &receipt, nil
}

// Reconcile only calls status, including after a lost commit response. It never
// stages a file, prepares, commits, aborts or repeats execution on startup.
func (s SegmentDeliveries) Reconcile(ctx context.Context, owner, project, task string, request exporting.Request, outputs []exporting.PublishedSegment) (*exporting.SegmentHandoffReceipt, error) {
	scope, manifest, e := segmentScope(project, task, request, outputs)
	if e != nil {
		return nil, e
	}
	rawScope, _ := json.Marshal(scope)
	rawManifest, _ := json.Marshal(manifest)
	var state, connection, storedScope, storedManifest string
	var prior sql.NullString
	e = s.Store.db.QueryRowContext(ctx, `SELECT d.state,g.connection_id,g.scope,g.manifest,g.receipt FROM video_segment_deliveries d JOIN video_go_segment_handoffs_v1 g ON g.task_id=d.task_id AND g.owner_user_id=d.owner_user_id WHERE d.task_id=? AND d.owner_user_id=? AND d.project_id=?`, task, owner, project).Scan(&state, &connection, &storedScope, &storedManifest, &prior)
	if e != nil {
		return nil, segmentUnknown()
	}
	if state != "commit" && state != "published" && state != "abort" && state != "aborted" || connection != request.Destination.Connection || !bytes.Equal([]byte(storedScope), rawScope) || !bytes.Equal([]byte(storedManifest), rawManifest) {
		return nil, segmentUnknown()
	}
	var receipt exporting.SegmentHandoffReceipt
	if state == "abort" || state == "aborted" {
		if prior.Valid {
			if json.Unmarshal([]byte(prior.String), &receipt) != nil || receipt.State != "aborted" {
				return nil, segmentUnknown()
			}
			return nil, exporting.ErrSegmentAborted
		}
		receipt, e = s.Remote.Operation(ctx, owner, connection, scope, "status")
		if e != nil || receipt.State != "aborted" {
			return nil, segmentUnknown()
		}
		if e = s.saveAborted(ctx, owner, scope, receipt); e != nil {
			return nil, e
		}
		return nil, exporting.ErrSegmentAborted
	}
	if prior.Valid {
		if json.Unmarshal([]byte(prior.String), &receipt) != nil || validSegmentHandoff(receipt, scope, len(outputs)) != nil {
			return nil, segmentUnknown()
		}
		return &receipt, nil
	}
	receipt, e = s.Remote.Operation(ctx, owner, connection, scope, "status")
	if e != nil || receipt.State != "published" {
		return nil, segmentUnknown()
	}
	if e = s.saveReceipt(ctx, owner, scope, len(outputs), receipt); e != nil {
		return nil, e
	}
	return &receipt, nil
}
