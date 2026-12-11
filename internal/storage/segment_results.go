package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

func settleNativeSegments(ctx context.Context, tx *sql.Tx, h *OwnedVideoExport, o exporting.Observation, detail map[string]json.RawMessage) error {
	var selected []map[string]any
	if json.Unmarshal(detail["segments"], &selected) != nil || len(selected) != len(o.Segments) {
		return fault.New(409, "segment_receipt_invalid", "分段来源数量与结果不符")
	}
	var input segmentInput
	if json.Unmarshal(h.payload, &input) != nil || len(input.Segments) != len(selected) {
		return fault.New(409, "segment_receipt_invalid", "分段请求与结果不符")
	}
	var handoff *exporting.SegmentHandoffReceipt = o.Handoff
	if handoff != nil {
		var request exporting.Request
		if json.Unmarshal(h.frozen, &request) != nil {
			return segmentUnknown()
		}
		scope, _, e := segmentScope(h.project, h.task, request, o.Segments)
		if e != nil {
			return e
		}
		if e = validSegmentHandoff(*handoff, scope, len(o.Segments)); e != nil {
			return e
		}
		detail["nativeLocalSegments"], _ = json.Marshal(o.Segments)
	}
	results := []any{}
	seen := map[string]bool{}
	for i, file := range o.Segments {
		if seen[file.Asset.ID] {
			return fault.New(409, "segment_receipt_invalid", "分段原件身份重复")
		}
		seen[file.Asset.ID] = true
		if err := exportWriteOne(ctx, tx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'ready',?,?,'{}',0,?,?)`, file.Asset.ID, h.project, string(file.Probe), file.SHA, stamp(), stamp()); err != nil {
			return err
		}
		config := input.Segments[i]
		spec := map[string]any{"resolution": config.Resolution, "fps": config.FPS, "quality": config.Quality, "audioMode": config.Audio}
		source := selected[i]
		source["status"], source["progress"], source["assetId"], source["nodeId"], source["outputFilename"], source["outputProbe"], source["spec"] = "completed", 100, file.Asset.ID, nil, file.Asset.OriginalFilename, json.RawMessage(file.Probe), spec
		if handoff != nil {
			source["downloadAssetId"] = file.Asset.ID
			source["assetId"], source["nodeId"] = handoff.Assets[i], handoff.Nodes[i]
		}
		results = append(results, map[string]any{"name": source["name"], "assetId": source["assetId"], "nodeId": source["nodeId"], "spec": spec})
	}
	var err error
	detail["segments"], err = json.Marshal(selected)
	if err != nil {
		return err
	}
	detail["results"], err = json.Marshal(results)
	detail["targetProjectId"] = json.RawMessage("null")
	if handoff != nil {
		detail["targetProjectId"], _ = json.Marshal(handoff.Project)
		if err = exportWriteOne(ctx, tx, `UPDATE video_segment_deliveries SET state='published' WHERE task_id=? AND owner_user_id=? AND state='commit'`, h.task, h.owner); err != nil {
			return err
		}
	}
	return err
}
