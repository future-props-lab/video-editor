package storage

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func stringValue(value any) string { out, _ := value.(string); return out }
func (s *Projects) Media(ctx context.Context, owner, id string) ([]json.RawMessage, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return nil, err
	}
	originals, err := s.Files.ProjectFiles(ctx, owner, id, assets.VideoProject)
	if err != nil {
		return nil, err
	}
	rows, err := s.rowsJSON(ctx, "SELECT * FROM video_editor_asset_metadata WHERE project_id=?", map[string]bool{"probe": true, "default_effects": true}, id)
	if err != nil {
		return nil, err
	}
	metadata := map[string]map[string]any{}
	for _, row := range rows {
		metadata[stringValue(row["asset_id"])] = row
	}
	out := []json.RawMessage{}
	for _, file := range originals {
		if file.OwnerID != owner || !file.VideoProjectID.Valid || file.VideoProjectID.String != id || file.ProjectID.Valid || file.GalgameProjectID.Valid || file.MotionProjectID.Valid {
			return nil, fault.New(409, "media_scope_invalid", "原件描述与当前账号/剪辑项目不符")
		}
		row := metadata[file.ID]
		if row == nil {
			continue
		}
		raw, err := assetOutput(id, file, row)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}
