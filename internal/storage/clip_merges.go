package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"sort"
	"strings"
	"unicode/utf8"
)

func mergeIDs(source map[string]any) []string {
	ids := map[string]bool{}
	clips, _ := source["clips"].([]any)
	for _, c := range clips {
		clip, _ := c.(map[string]any)
		id, _ := clip["assetId"].(string)
		ids[id] = true
	}
	out := []string{}
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
func sourceFingerprints(ctx context.Context, q query, project string, source map[string]any) ([]any, error) {
	out := []any{}
	for _, id := range mergeIDs(source) {
		var fingerprint, state string
		var revision int64
		if err := q.QueryRowContext(ctx, `SELECT fingerprint,revision,processing_status FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, project, id).Scan(&fingerprint, &revision, &state); err != nil {
			return nil, fault.New(422, "asset_not_ready", "视频素材尚未准备好")
		}
		if state != "ready" {
			return nil, fault.New(422, "asset_not_ready", "视频素材尚未准备好")
		}
		out = append(out, []any{id, fingerprint, revision})
	}
	return out, nil
}
func (s *Projects) MergeContexts(ctx context.Context, owner, project string, batch document.Batch) (map[string]map[string]any, error) {
	return mergeContexts(ctx, s.db, owner, project, batch)
}
func mergeContexts(ctx context.Context, q query, owner, project string, batch document.Batch) (map[string]map[string]any, error) {
	contexts := map[string]map[string]any{}
	for _, op := range batch.Operations {
		kind, _ := op["type"].(string)
		if kind != "applyClipMerge" && kind != "undoClipMerge" {
			continue
		}
		id, _ := op["taskId"].(string)
		task, err := loadExportTask(ctx, q, owner, project, id)
		if err != nil {
			return nil, err
		}
		if task.Kind != "clip_merge" {
			return nil, fault.New(404, "not_found", "合并任务不存在")
		}
		if task.Status != "completed" || task.OutputAssetID == nil {
			return nil, fault.New(422, "merge_not_ready", "合并视频尚未就绪")
		}
		var ready bool
		if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=? AND processing_status='ready')`, *task.OutputAssetID, project).Scan(&ready); err != nil {
			return nil, err
		}
		if !ready {
			return nil, fault.New(422, "merge_not_ready", "合并视频尚未就绪")
		}
		detail := map[string]any{}
		decoder := json.NewDecoder(bytes.NewReader(task.Detail))
		decoder.UseNumber()
		if decoder.Decode(&detail) != nil {
			return nil, fault.New(409, "merge_receipt_invalid", "合并任务来源无效")
		}
		source, ok := detail["source"].(map[string]any)
		if !ok {
			return nil, fault.New(409, "merge_receipt_invalid", "合并任务来源无效")
		}
		if kind == "applyClipMerge" {
			current, err := sourceFingerprints(ctx, q, project, source)
			if err != nil {
				return nil, err
			}
			a, _ := json.Marshal(current)
			b, _ := json.Marshal(detail["sourceAssets"])
			if !bytes.Equal(a, b) {
				return nil, fault.New(422, "merge_source_changed", "源素材已变更，请重新合并")
			}
		}
		detail["assetId"] = *task.OutputAssetID
		contexts[id] = detail
	}
	return contexts, nil
}
func cleanExportStem(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 32 {
			return '_'
		}
		return r
	}, name)
	raw := []byte(name)
	if len(raw) > 200 {
		raw = raw[:200]
		for !utf8.Valid(raw) {
			raw = raw[:len(raw)-1]
		}
	}
	return string(raw)
}
func (s *VideoExportStore) AdmitOperation(ctx context.Context, owner, project string, in exporting.OperationInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	if in.Kind == "segment_export" {
		return s.admitSegments(ctx, owner, project, in, fresh)
	}
	if in.Kind == "asset_bake" {
		return s.admitBake(ctx, owner, project, in, fresh)
	}
	if in.Kind == "preview_render" {
		return s.admitPreview(ctx, owner, project, in, fresh)
	}
	if in.Kind != "clip_merge" {
		return exporting.Task{}, nil, fault.New(422, "invalid_task_kind", "任务类型无效")
	}
	var input struct {
		Expected jsonio.Integer64 `json:"expectedRevision"`
		Request  string           `json:"requestId"`
		IDs      []string         `json:"clipIds"`
		Name     string           `json:"name"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Body, &fields) != nil || fields["expectedRevision"] == nil || json.Unmarshal(in.Body, &input) != nil || input.Expected < 0 || utf8.RuneCountInString(input.Request) < 8 || utf8.RuneCountInString(input.Request) > 64 || len(input.IDs) < 2 || len(input.IDs) > 100 || utf8.RuneCountInString(input.Name) > 255 || strings.TrimSpace(input.Name) == "" {
		return exporting.Task{}, nil, fault.New(422, "validation_error", "合并输入无效")
	}
	seen := map[string]bool{}
	for _, id := range input.IDs {
		if id == "" || utf8.RuneCountInString(id) > 64 || seen[id] {
			return exporting.Task{}, nil, fault.New(422, "validation_error", "片段 ID 必须有效且不得重复")
		}
		seen[id] = true
	}
	input.Name = strings.TrimSpace(input.Name)
	payload, _ := json.Marshal(input)
	planner := func(ctx context.Context, q exportQuery, id string) (exportPlan, error) {
		timeline, err := timelineSnapshot(ctx, q, owner, project)
		if err != nil {
			return exportPlan{}, err
		}
		if timeline.Revision != int64(input.Expected) {
			return exportPlan{}, fault.Revision(int64(input.Expected), timeline.Revision, timeline)
		}
		doc, err := document.Normalize(timeline.Document)
		if err != nil {
			return exportPlan{}, err
		}
		source, err := doc.MergeSelection(input.IDs)
		if err != nil {
			return exportPlan{}, err
		}
		fingerprints, err := sourceFingerprints(ctx, q, project, source)
		if err != nil {
			return exportPlan{}, err
		}
		render, err := doc.MergeSnapshot(source)
		if err != nil {
			return exportPlan{}, err
		}
		raw, err := render.JSON()
		if err != nil {
			return exportPlan{}, err
		}
		files := []exporting.Input{}
		for _, item := range fingerprints {
			entry := item.([]any)
			files = append(files, exporting.Input{ID: entry[0].(string), SHA256: entry[1].(string)})
		}
		var start, duration jsonio.Integer64
		a, _ := json.Marshal(source["startUs"])
		b, _ := json.Marshal(source["durationUs"])
		_ = json.Unmarshal(a, &start)
		_ = json.Unmarshal(b, &duration)
		settings := source["settings"].(map[string]any)
		request := exporting.Request{Document: raw, Preset: fmt.Sprint("1080p", settings["fps"]), StartUS: int64(start), EndUS: int64(start + duration), Filename: cleanExportStem(input.Name) + "-" + id[:8] + ".mov", Transparent: true, Files: files}
		if err = request.Validate(); err != nil {
			return exportPlan{}, err
		}
		detail, _ := json.Marshal(map[string]any{"source": source, "sourceAssets": fingerprints, "name": input.Name})
		return exportPlan{request: request, snapshot: timeline.Document, payload: payload, detail: detail, kind: in.Kind}, nil
	}
	task, owned, err := s.admitPlanned(ctx, owner, project, input.Request, fresh, planner, func(ctx context.Context, q query, task ExportTask) error {
		var prior string
		if err := q.QueryRowContext(ctx, `SELECT request_payload FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND id=?`, owner, project, task.ID).Scan(&prior); err != nil {
			return err
		}
		if task.Kind != in.Kind || !bytes.Equal([]byte(prior), payload) {
			return fault.New(422, "request_id_reused", "requestId 已用于不同任务")
		}
		return nil
	})
	if owned == nil {
		return task, nil, err
	}
	return task, owned, err
}
