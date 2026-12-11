package storage

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/google/uuid"
)

// PlaceBakeOutput uses the normal timeline CAS and retention transaction. As in
// the source implementation, a concurrent edit may win without losing the bake.
func (s *VideoExportStore) PlaceBakeOutput(ctx context.Context, owner, project, task, output string, fresh func(context.Context) error) error {
	current, err := s.ExportTask(ctx, owner, project, task)
	if err != nil {
		return err
	}
	if current.Kind != "asset_bake" {
		return nil
	}
	request := uuid.NewSHA1(uuid.NameSpaceURL, []byte("video-bake-organization:"+task)).String()
	var recorded bool
	if err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_operation_batches WHERE owner_user_id=? AND project_id=? AND request_id=?)`, owner, project, request).Scan(&recorded); err != nil {
		return err
	}
	if recorded {
		return nil
	}
	var raw string
	if err = s.db.QueryRowContext(ctx, `SELECT request_payload FROM video_editor_tasks WHERE id=? AND owner_user_id=? AND project_id=?`, task, owner, project).Scan(&raw); err != nil {
		return err
	}
	var payload struct {
		Asset string `json:"assetId"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil || payload.Asset == "" {
		return fault.New(409, "bake_receipt_invalid", "烘焙来源不符")
	}
	timeline, err := s.Timeline(ctx, owner, project)
	if err != nil {
		return err
	}
	doc, err := document.Normalize(timeline.Document)
	if err != nil {
		return err
	}
	organization, _ := doc.Value["assetOrganization"].(map[string]any)
	if organization == nil {
		organization = map[string]any{"folders": []any{}, "rootAssetIds": []any{}}
	}
	insert := func(ids []any) []any {
		for _, id := range ids {
			if id == output {
				return ids
			}
		}
		for i, id := range ids {
			if id == payload.Asset {
				return append(append(append([]any{}, ids[:i+1]...), output), ids[i+1:]...)
			}
		}
		return append(ids, output)
	}
	folders, _ := organization["folders"].([]any)
	placed := false
	for _, value := range folders {
		folder, _ := value.(map[string]any)
		ids, _ := folder["assetIds"].([]any)
		for _, id := range ids {
			if id == payload.Asset {
				folder["assetIds"] = insert(ids)
				placed = true
				break
			}
		}
		if placed {
			break
		}
	}
	if !placed {
		ids, _ := organization["rootAssetIds"].([]any)
		found := false
		for _, id := range ids {
			if id == payload.Asset {
				found = true
			}
		}
		if !found {
			ids = append(ids, payload.Asset)
		}
		organization["rootAssetIds"] = insert(ids)
	}
	organization["folders"] = folders
	batch := document.Batch{Expected: timeline.Revision, Request: request, Operations: []map[string]any{{"type": "setAssetOrganization", "organization": organization}}}
	candidate, err := doc.Apply(batch)
	if err != nil {
		return err
	}
	_, err = s.CommitTimeline(ctx, owner, project, batch, candidate, fresh)
	var problem *fault.Error
	if errors.As(err, &problem) && problem.Code == "revision_conflict" {
		return nil
	}
	return err
}
