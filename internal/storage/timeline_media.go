package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
)

func (s *Projects) TimelineFacts(ctx context.Context, owner, id string, ids []string) (map[string]document.AssetFact, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return nil, err
	}
	if s.Files == nil {
		return nil, fault.New(503, "media_unavailable", "剪辑素材描述组件不可用")
	}
	originals, err := s.Files.ProjectFiles(ctx, owner, id, assets.VideoProject)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	facts := map[string]document.AssetFact{}
	for _, file := range originals {
		if !wanted[file.ID] {
			continue
		}
		if file.OwnerID != owner || !file.VideoProjectID.Valid || file.VideoProjectID.String != id || file.ProjectID.Valid || file.GalgameProjectID.Valid || file.MotionProjectID.Valid {
			return nil, fault.New(409, "media_scope_invalid", "原件描述与当前账号/剪辑项目不符")
		}
		var state, raw string
		err := s.db.QueryRowContext(ctx, `SELECT processing_status,probe FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, id, file.ID).Scan(&state, &raw)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		var probe struct {
			Duration jsonio.Integer64 `json:"durationUs"`
		}
		if err := json.Unmarshal([]byte(raw), &probe); err != nil {
			return nil, err
		}
		facts[file.ID] = document.AssetFact{Kind: file.Kind, Processing: state, DurationUS: int64(probe.Duration)}
	}
	return facts, nil
}
func checkTimelineMedia(ctx context.Context, q query, id string, ids []string) error {
	for _, asset := range ids {
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?)`, id, asset).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fault.New(422, "invalid_asset", "素材已从当前项目删除")
		}
	}
	return nil
}
