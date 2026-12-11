package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/document"
	"slices"
)

func digest(value []byte) string { sum := sha256.Sum256(value); return hex.EncodeToString(sum[:]) }
func (s *Projects) previewIdentity(ctx context.Context, owner, id string) (string, bool, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return "", false, err
	}
	var raw string
	var revision int64
	if err := s.db.QueryRowContext(ctx, "SELECT document,revision FROM video_editor_timelines WHERE project_id=?", id).Scan(&raw, &revision); err != nil {
		return "", false, err
	}
	doc, err := document.Normalize([]byte(raw))
	if err != nil {
		return "", false, err
	}
	duration, err := doc.Duration()
	if err != nil {
		return "", false, err
	}
	ids := doc.AssetIDs()
	fingerprints := []string{}
	ready := map[string]bool{}
	rows, err := s.rowsJSON(ctx, "SELECT asset_id,fingerprint,revision,processing_status FROM video_editor_asset_metadata WHERE project_id=?", nil, id)
	if err != nil {
		return "", false, err
	}
	for _, row := range rows {
		asset := stringValue(row["asset_id"])
		if slices.Contains(ids, asset) {
			fingerprints = append(fingerprints, fmt.Sprint(asset, ":", row["fingerprint"], ":", row["revision"]))
			if row["processing_status"] == "ready" {
				ready[asset] = true
			}
		}
	}
	slices.Sort(fingerprints)
	settings := doc.Value["settings"].(map[string]any)
	preset := "720p" + fmt.Sprint(settings["fps"])
	canonical, err := jsonio.PythonJSONASCIICompact(map[string]any{"revision": revision, "document": json.RawMessage(raw), "assets": fingerprints, "preset": preset, "startUs": 0, "endUs": duration})
	if err != nil {
		return "", false, err
	}
	fingerprint := digest([]byte(owner + ":" + id + ":2:" + digest(canonical)))
	return fingerprint, duration > 0 && len(ready) == len(ids), nil
}
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		n, _ := v.Float64()
		return n != 0
	case float64:
		return v != 0
	case int64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}
func (s *Projects) Previews(ctx context.Context, owner, id string) ([]json.RawMessage, error) {
	fingerprint, ready, err := s.previewIdentity(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	if !ready {
		fingerprint = ""
	}
	rows, err := s.rowsJSON(ctx, "SELECT * FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind='preview_render' ORDER BY created_at DESC,id", map[string]bool{"request_payload": true, "result_detail": true}, owner, id)
	if err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, row := range rows {
		detail, _ := row["result_detail"].(map[string]any)
		if detail == nil {
			detail = map[string]any{}
		}
		if truthy(detail["retired"]) {
			continue
		}
		input, ok := row["request_payload"].(map[string]any)
		if !ok || input["expectedRevision"] == nil {
			return nil, fault.New(409, "preview_receipt_invalid", "原预览任务缺少时间轴版本，请保留回执后核对")
		}
		valid := row["status"] == "completed" && detail["fingerprint"] == fingerprint
		value := map[string]any{"id": row["id"], "projectId": row["project_id"], "requestId": row["request_id"], "kind": row["kind"], "status": row["status"], "progress": row["progress"], "outputAssetId": row["output_asset_id"], "error": row["error"], "resultDetail": detail, "revision": row["revision"], "createdAt": timestamp(stringValue(row["created_at"])), "updatedAt": timestamp(stringValue(row["updated_at"])), "valid": valid, "timelineRevision": input["expectedRevision"], "mediaUrl": nil}
		if valid {
			value["mediaUrl"] = "/v1/video-editor/projects/" + id + "/preview/renders/" + stringValue(row["id"]) + "/media"
		}
		raw, err := contracts.Read("VideoEditorPreviewRenderOut", value)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}
