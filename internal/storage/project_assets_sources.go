package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

// ProjectAssetSources reads only this explicitly supplied application's Assets
// ledger. It never discovers sibling/Core databases or initializes a missing DB.
type ProjectAssetSources struct{ files *sql.DB }

func NewProjectAssetSources(ctx context.Context, files *sql.DB) (*ProjectAssetSources, error) {
	if files == nil {
		return nil, fault.New(503, "assets_unavailable", "本应用原件账本未连接")
	}
	if err := assets.Check(ctx, files); err != nil {
		return nil, err
	}
	return &ProjectAssetSources{files: files}, nil
}
func (s *ProjectAssetSources) ProjectAssetSources(ctx context.Context, owner string) ([]projectassets.Source, error) {
	if owner == "" {
		return nil, fault.New(403, "forbidden", "需要当前账号素材范围")
	}
	// Preserve original available(): LIMIT precedes extension filtering. Project
	// sources may include legacy records in this same owned Assets ledger; their
	// original bytes will still pass through the public Content/Prepare ports.
	rows, err := s.files.QueryContext(ctx, `SELECT id,display_name,media_kind,mime_type,original_filename,project_id,galgame_project_id FROM visual_assets WHERE owner_user_id=? AND video_editor_project_id IS NULL ORDER BY updated_at DESC LIMIT 500`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []projectassets.Source{}
	for rows.Next() {
		var source projectassets.Source
		var filename string
		var visual, galgame sql.NullString
		if err = rows.Scan(&source.ID, &source.DisplayName, &source.Kind, &source.MIME, &filename, &visual, &galgame); err != nil {
			return nil, err
		}
		if !projectassets.EditableFilename(filename) {
			continue
		}
		source.Application = projectassets.SourceApplication(visual.String, galgame.String)
		result = append(result, source)
	}
	return result, rows.Err()
}
