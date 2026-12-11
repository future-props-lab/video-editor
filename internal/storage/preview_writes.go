package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"unicode/utf8"
)

func previewPlan(ctx context.Context, q exportQuery, owner, project string, expected int64, requestID string) (exportPlan, error) {
	_, snapshot, err := exportSnapshot(ctx, q, owner, project)
	if err != nil {
		return exportPlan{}, err
	}
	doc, err := document.Normalize(snapshot.Document)
	if err != nil {
		return exportPlan{}, err
	}
	preset := fmt.Sprint("720p", doc.Value["settings"].(map[string]any)["fps"])
	preview, err := exporting.Preflight(snapshot, exporting.PreviewInput{Expected: jsonio.Integer64(expected), Preset: preset})
	if err != nil {
		return exportPlan{}, err
	}
	if !preview.Ready {
		return exportPlan{}, fault.New(422, "render_not_ready", "时间线或素材尚未就绪")
	}
	fingerprint := digest([]byte(owner + ":" + project + ":2:" + preview.Fingerprint))
	files := []exporting.Input{}
	for _, f := range snapshot.Assets {
		files = append(files, exporting.Input{ID: f.ID, SHA256: f.Fingerprint})
	}
	request := exporting.Request{Document: snapshot.Document, Preset: preset, StartUS: 0, EndUS: preview.DurationUS, Filename: "preview.mp4", Files: files, Preview: true}
	if err = request.Validate(); err != nil {
		return exportPlan{}, err
	}
	payload, _ := json.Marshal(map[string]any{"expectedRevision": expected, "requestId": requestID, "preset": preset})
	detail, _ := json.Marshal(map[string]any{"fingerprint": fingerprint, "durationUs": preview.DurationUS, "preset": preset})
	return exportPlan{request: request, snapshot: snapshot.Document, payload: payload, detail: detail, kind: "preview_render"}, nil
}
func (s *VideoExportStore) admitPreview(ctx context.Context, owner, project string, in exporting.OperationInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	var input struct {
		Expected jsonio.Integer64 `json:"expectedRevision"`
		Request  string           `json:"requestId"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Body, &fields) != nil || fields["expectedRevision"] == nil || json.Unmarshal(in.Body, &input) != nil || input.Expected < 0 || utf8.RuneCountInString(input.Request) < 8 || utf8.RuneCountInString(input.Request) > 64 {
		return exporting.Task{}, nil, fault.New(422, "validation_error", "预览请求无效")
	}
	if err := assetFresh(ctx, fresh); err != nil {
		return exporting.Task{}, nil, err
	}
	plan, err := previewPlan(ctx, s.db, owner, project, int64(input.Expected), input.Request)
	if err != nil {
		return exporting.Task{}, nil, err
	}
	var planned map[string]any
	json.Unmarshal(plan.detail, &planned)
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND (kind='preview_render' OR request_id=?) ORDER BY created_at DESC,id`, owner, project, input.Request)
	if err != nil {
		return exporting.Task{}, nil, err
	}
	var found *ExportTask
	for rows.Next() {
		task, e := scanExportTask(rows)
		if e != nil {
			rows.Close()
			return task, nil, e
		}
		var detail map[string]any
		json.Unmarshal(task.Detail, &detail)
		retired := truthy(detail["retired"])
		matches := detail["fingerprint"] == planned["fingerprint"]
		if task.RequestID == input.Request && (task.Kind != "preview_render" || retired || !matches) {
			rows.Close()
			return task, nil, fault.New(422, "preview_request_changed", "请求标识已用于其他快照或已清理任务")
		}
		if !retired && matches && (task.Status == "completed" || task.Status == "queued" || task.Status == "running") {
			copy := task
			found = &copy
		}
		if !retired && !matches && (task.Status == "queued" || task.Status == "running") {
			rows.Close()
			return task, nil, fault.New(422, "preview_active", "请先取消正在进行的预渲染")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return exporting.Task{}, nil, err
	}
	if found != nil {
		return *found, nil, nil
	}
	planner := func(ctx context.Context, q exportQuery, id string) (exportPlan, error) {
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind='preview_render' AND COALESCE(json_extract(result_detail,'$.retired'),0)=0 AND (status IN ('queued','running') OR (status='completed' AND json_extract(result_detail,'$.fingerprint')=?)))`, owner, project, planned["fingerprint"]).Scan(&exists); err != nil {
			return exportPlan{}, err
		}
		if exists {
			return exportPlan{}, fault.New(409, "preview_admission_changed", "预览任务已更新，请读取现有任务")
		}
		return previewPlan(ctx, q, owner, project, int64(input.Expected), input.Request)
	}
	task, owned, err := s.admitPlanned(ctx, owner, project, input.Request, fresh, planner, func(ctx context.Context, q query, t ExportTask) error {
		var payload string
		if err := q.QueryRowContext(ctx, `SELECT request_payload FROM video_editor_tasks WHERE id=?`, t.ID).Scan(&payload); err != nil {
			return err
		}
		if t.Kind != "preview_render" || !bytes.Equal([]byte(payload), plan.payload) {
			return fault.New(422, "preview_request_changed", "请求标识已用于其他快照")
		}
		return nil
	})
	if owned == nil {
		return task, nil, err
	}
	return task, owned, err
}
func (s *Projects) PreviewTask(ctx context.Context, owner, project, id string) (json.RawMessage, error) {
	items, err := s.Previews(ctx, owner, project)
	if err != nil {
		return nil, err
	}
	for _, raw := range items {
		var item struct{ ID string }
		if json.Unmarshal(raw, &item) == nil && item.ID == id {
			return raw, nil
		}
	}
	return nil, fault.New(404, "not_found", "预渲染任务不存在")
}
func (s *Projects) PreviewOutput(ctx context.Context, owner, project, id string) (exporting.Output, error) {
	raw, err := s.PreviewTask(ctx, owner, project, id)
	if err != nil {
		return exporting.Output{}, err
	}
	var task struct {
		Valid  bool
		Detail struct {
			Output exporting.Output `json:"nativeOutput"`
		} `json:"resultDetail"`
	}
	if json.Unmarshal(raw, &task) != nil || !task.Valid {
		return exporting.Output{}, fault.New(404, "not_found", "预览缓存已过期或尚未就绪")
	}
	return task.Detail.Output, nil
}
func (s *Projects) ClearPreviews(ctx context.Context, owner, project string, fresh func(context.Context) error) error {
	if err := assetFresh(ctx, fresh); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := availableProject(ctx, tx, owner, project); err != nil {
			return err
		}
		var expected int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind='preview_render' AND COALESCE(json_extract(result_detail,'$.retired'),0)=0`, owner, project).Scan(&expected); err != nil {
			return err
		}
		changed, err := tx.ExecContext(ctx, `UPDATE video_editor_tasks SET result_detail=json_set(result_detail,'$.retired',json('true')),cancel_requested=1,revision=revision+1,updated_at=? WHERE owner_user_id=? AND project_id=? AND kind='preview_render' AND COALESCE(json_extract(result_detail,'$.retired'),0)=0`, stamp(), owner, project)
		if err != nil {
			return err
		}
		actual, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if actual != expected {
			return fault.New(409, "preview_clear_unconfirmed", "预览清理事务未完整写入")
		}
		return nil
	})
}
