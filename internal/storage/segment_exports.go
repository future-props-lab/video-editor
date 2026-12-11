package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

type segmentItem struct {
	Clip       string          `json:"clipId"`
	Name       string          `json:"name"`
	Resolution string          `json:"resolution"`
	FPS        json.RawMessage `json:"fps"`
	Quality    string          `json:"quality"`
	Audio      string          `json:"audioMode"`
}
type segmentInput struct {
	Expected jsonio.Integer64 `json:"expectedRevision"`
	Request  string           `json:"requestId"`
	Target   json.RawMessage  `json:"target"`
	Segments []segmentItem    `json:"segments"`
}

func (s *VideoExportStore) admitSegments(ctx context.Context, owner, project string, in exporting.OperationInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	var input segmentInput
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Body, &fields) != nil || fields["expectedRevision"] == nil || fields["target"] == nil || json.Unmarshal(in.Body, &input) != nil || input.Expected < 0 || utf8.RuneCountInString(input.Request) < 8 || utf8.RuneCountInString(input.Request) > 64 || len(input.Segments) < 1 || len(input.Segments) > 100 {
		return exporting.Task{}, nil, fault.New(422, "validation_error", "分段导出输入无效")
	}
	seen := map[string]bool{}
	for i := range input.Segments {
		item := &input.Segments[i]
		if item.Clip == "" || utf8.RuneCountInString(item.Clip) > 64 || seen[item.Clip] || utf8.RuneCountInString(item.Name) < 1 || utf8.RuneCountInString(item.Name) > 120 || strings.TrimSpace(item.Name) == "" {
			return exporting.Task{}, nil, fault.New(422, "validation_error", "同一 Clip 不能重复导出，分段名称不能为空")
		}
		seen[item.Clip] = true
		item.Name = strings.TrimSpace(item.Name)
		if item.Resolution == "" {
			item.Resolution = "source"
		}
		if len(item.FPS) == 0 {
			item.FPS = json.RawMessage(`"source"`)
		}
		if item.Quality == "" {
			item.Quality = "balanced"
		}
		if item.Audio == "" {
			item.Audio = "keep"
		}
	}
	payload, _ := json.Marshal(input)
	if prior, e := scanExportTask(s.db.QueryRowContext(ctx, `SELECT `+exportTaskColumns+` FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, project, input.Request)); e == nil {
		var previous string
		if err := s.db.QueryRowContext(ctx, `SELECT request_payload FROM video_editor_tasks WHERE id=?`, prior.ID).Scan(&previous); err != nil {
			return exporting.Task{}, nil, err
		}
		if prior.Kind != "segment_export" || previous != string(payload) {
			return exporting.Task{}, nil, fault.New(422, "request_id_reused", "requestId 已用于不同任务")
		}
		if err := assetFresh(ctx, fresh); err != nil {
			return exporting.Task{}, nil, err
		}
		return prior, nil, nil
	}
	var destination *exporting.SegmentDestination
	if len(input.Target) > 0 && !bytes.Equal(bytes.TrimSpace(input.Target), []byte("null")) {
		if s.Targets == nil {
			return exporting.Task{}, nil, fault.New(503, "segment_target_unavailable", "请先连接已获授权的视觉工坊")
		}
		planned, err := s.Targets.Plan(ctx, owner, input.Target, fresh)
		if err != nil {
			return exporting.Task{}, nil, err
		}
		destination = &planned
	}
	planner := func(ctx context.Context, q exportQuery, id string) (exportPlan, error) {
		_, snapshot, err := exportSnapshot(ctx, q, owner, project)
		if err != nil {
			return exportPlan{}, err
		}
		if snapshot.Revision != int64(input.Expected) {
			return exportPlan{}, fault.Revision(int64(input.Expected), snapshot.Revision, snapshot)
		}
		doc, err := document.Normalize(snapshot.Document)
		if err != nil {
			return exportPlan{}, err
		}
		type clipFact struct {
			ID, Kind, Asset string
			Start, Duration int64
			Rate            float64
		}
		clips := map[string]clipFact{}
		for _, raw := range doc.Tracks() {
			track := raw.(map[string]any)
			items, _ := track["clips"].([]any)
			for _, raw := range items {
				c := raw.(map[string]any)
				id, _ := c["id"].(string)
				asset, _ := c["assetId"].(string)
				kind, _ := c["kind"].(string)
				rate := 1.0
				if v, ok := c["playbackRate"].(json.Number); ok {
					rate, _ = v.Float64()
				}
				var start, duration jsonio.Integer64
				a, _ := json.Marshal(c["sourceInUs"])
				b, _ := json.Marshal(c["durationUs"])
				json.Unmarshal(a, &start)
				json.Unmarshal(b, &duration)
				clips[id] = clipFact{id, kind, asset, int64(start), int64(duration), rate}
			}
		}
		request := exporting.Request{Destination: destination, Document: snapshot.Document, Preset: "720p30", Filename: "segments.mp4", StartUS: 0, Files: []exporting.Input{}, Segments: []exporting.Segment{}}
		selected := []map[string]any{}
		ids := map[string]bool{}
		for _, item := range input.Segments {
			clip, ok := clips[item.Clip]
			if !ok || clip.Kind != "video" || clip.Asset == "" {
				return exportPlan{}, fault.New(422, "clip_not_found", "所选视频片段不存在")
			}
			if clip.Start < 0 || clip.Duration <= 0 || math.IsNaN(clip.Rate) || math.IsInf(clip.Rate, 0) {
				return exportPlan{}, fault.New(422, "invalid_source_range", "分段源范围无效")
			}
			request.Segments = append(request.Segments, exporting.Segment{Label: item.Name, Asset: clip.Asset, Filename: exporting.SegmentName(item.Name), SourceUS: clip.Start, DurationUS: clip.Duration, Rate: clip.Rate, Resolution: item.Resolution, FPS: item.FPS, Quality: item.Quality, Audio: item.Audio})
			request.EndUS = max(request.EndUS, clip.Duration)
			ids[clip.Asset] = true
			selected = append(selected, map[string]any{"clipId": clip.ID, "name": item.Name, "sourceInUs": clip.Start, "playbackRate": clip.Rate, "durationUs": clip.Duration, "assetId": clip.Asset, "status": "queued", "progress": 0})
		}
		for _, fact := range snapshot.Assets {
			if ids[fact.ID] {
				if fact.Processing != "ready" {
					return exportPlan{}, fault.New(422, "asset_not_ready", "部分视频素材尚未处理完成")
				}
				request.Files = append(request.Files, exporting.Input{ID: fact.ID, SHA256: fact.Fingerprint})
			}
		}
		sort.Slice(request.Files, func(i, j int) bool { return request.Files[i].ID < request.Files[j].ID })
		if err = request.Validate(); err != nil {
			return exportPlan{}, err
		}
		detailValue := map[string]any{"timelineRevision": int64(input.Expected), "importRequested": destination != nil, "targetCanvasRevision": nil, "segments": selected}
		if destination != nil {
			detailValue["targetCanvasRevision"] = destination.Target.Expected
		}
		detail, _ := json.Marshal(detailValue)
		return exportPlan{request: request, snapshot: snapshot.Document, payload: payload, detail: detail, kind: "segment_export"}, nil
	}
	task, owned, err := s.admitPlanned(ctx, owner, project, input.Request, fresh, planner, func(ctx context.Context, q query, t ExportTask) error {
		var prior string
		if err := q.QueryRowContext(ctx, `SELECT request_payload FROM video_editor_tasks WHERE id=?`, t.ID).Scan(&prior); err != nil {
			return err
		}
		if t.Kind != "segment_export" || !bytes.Equal([]byte(prior), payload) {
			return fault.New(422, "request_id_reused", "requestId 已用于不同任务")
		}
		return nil
	})
	if owned == nil {
		return task, nil, err
	}
	return task, owned, err
}
