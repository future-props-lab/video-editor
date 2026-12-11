package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"unicode/utf8"
)

func (s *VideoExportStore) admitBake(ctx context.Context, owner, project string, in exporting.OperationInput, fresh func(context.Context) error) (exporting.Task, exporting.OwnedExport, error) {
	var input struct {
		Expected jsonio.Integer64 `json:"expectedRevision"`
		Request  string           `json:"requestId"`
		Effects  json.RawMessage  `json:"effects"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Body, &fields) != nil || fields["expectedRevision"] == nil || json.Unmarshal(in.Body, &input) != nil || input.Expected < 0 || utf8.RuneCountInString(input.Request) < 8 || utf8.RuneCountInString(input.Request) > 64 {
		return exporting.Task{}, nil, fault.New(422, "validation_error", "烘焙请求无效")
	}
	if err := assetFresh(ctx, fresh); err != nil {
		return exporting.Task{}, nil, err
	}
	records, err := s.Files.ProjectFiles(ctx, owner, project, assets.VideoProject)
	if err != nil {
		return exporting.Task{}, nil, err
	}
	var name, kind string
	for _, a := range records {
		if a.ID == in.AssetID && a.OwnerID == owner && a.VideoProjectID.Valid && a.VideoProjectID.String == project && !a.ProjectID.Valid && !a.GalgameProjectID.Valid && !a.MotionProjectID.Valid {
			name, kind = a.DisplayName, a.Kind
		}
	}
	if kind == "" {
		return exporting.Task{}, nil, fault.New(404, "not_found", "素材不存在")
	}
	if kind != "image" && kind != "video" {
		return exporting.Task{}, nil, fault.New(422, "invalid_kind", "只有视频和图片可以烘焙抠像")
	}
	planner := func(ctx context.Context, q exportQuery, id string) (exportPlan, error) {
		if _, err := load(ctx, q, owner, project); err != nil {
			return exportPlan{}, err
		}
		var state, digest, defaultEffects, probe string
		var revision int64
		if err := q.QueryRowContext(ctx, `SELECT processing_status,fingerprint,default_effects,probe,revision FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, project, in.AssetID).Scan(&state, &digest, &defaultEffects, &probe, &revision); err != nil {
			return exportPlan{}, err
		}
		if revision != int64(input.Expected) {
			return exportPlan{}, fault.Revision(int64(input.Expected), revision, map[string]any{"revision": revision})
		}
		if state != "ready" {
			return exportPlan{}, fault.New(422, "asset_not_ready", "素材尚未处理完成")
		}
		effects := input.Effects
		if len(effects) == 0 || bytes.Equal(bytes.TrimSpace(effects), []byte("null")) {
			effects = []byte(defaultEffects)
		}
		var value map[string]any
		decoder := json.NewDecoder(bytes.NewReader(effects))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil {
			return exportPlan{}, fault.New(422, "validation_error", "抠像参数无效")
		}
		normalized, err := contracts.AssetDefaultEffects(value)
		if err != nil {
			return exportPlan{}, err
		}
		var checked map[string]any
		json.Unmarshal(normalized, &checked)
		chroma, ok := checked["chromaKey"].(map[string]any)
		if !ok || chroma["enabled"] != true {
			return exportPlan{}, fault.New(422, "chroma_required", "烘焙需要启用抠像参数")
		}
		var media struct {
			Duration jsonio.Integer64 `json:"durationUs"`
		}
		if json.Unmarshal([]byte(probe), &media) != nil {
			return exportPlan{}, fault.New(422, "asset_not_ready", "素材描述无效")
		}
		duration := int64(media.Duration)
		if duration == 0 {
			duration = 5_000_000
		}
		duration = max(int64(1), duration)
		clip := map[string]any{"id": id, "trackId": "bake-visual", "kind": kind, "name": name, "timelineStartUs": 0, "durationUs": duration, "assetId": in.AssetID, "fitMode": "contain", "muted": true, "chromaKey": chroma}
		raw, _ := json.Marshal(map[string]any{"tracks": []any{map[string]any{"id": "bake-visual", "kind": "visual", "name": "画面", "order": 0, "clips": []any{clip}}}})
		doc, err := document.Normalize(raw)
		if err != nil {
			return exportPlan{}, err
		}
		raw, err = doc.JSON()
		if err != nil {
			return exportPlan{}, err
		}
		stem := cleanExportStem(name) + "-baked-" + id[:8]
		request := exporting.Request{Document: raw, Preset: "1080p30", StartUS: 0, EndUS: duration, Filename: stem + ".mp4", VideoBake: true, Files: []exporting.Input{{ID: in.AssetID, SHA256: digest}}}
		if kind == "image" {
			request.VideoBake = false
			request.Filename = stem + ".png"
			request.ImageBake, _ = json.Marshal(chroma)
		}
		if err = request.Validate(); err != nil {
			return exportPlan{}, err
		}
		payload, _ := json.Marshal(map[string]any{"assetId": in.AssetID, "expectedRevision": int64(input.Expected), "effects": json.RawMessage(normalized)})
		detail, _ := json.Marshal(map[string]any{"sourceAssetId": in.AssetID, "mediaKind": kind})
		return exportPlan{request: request, snapshot: []byte(`{}`), payload: payload, detail: detail, kind: "asset_bake"}, nil
	}
	task, owned, err := s.admitPlanned(ctx, owner, project, input.Request, fresh, planner, func(ctx context.Context, q query, task ExportTask) error {
		if task.Kind != "asset_bake" {
			return fault.New(422, "request_conflict", "requestId 已被其他任务占用")
		}
		return nil
	})
	if owned == nil {
		return task, nil, err
	}
	return task, owned, err
}
