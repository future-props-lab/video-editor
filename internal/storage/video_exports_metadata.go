package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// Original RenderDelivery registers the exact output's ready metadata in the
// same business transaction as output_asset_id. Keep that source behavior so a
// completed movie is also a usable project asset, not only a download receipt.
func recordVideoExportMetadata(ctx context.Context, tx *sql.Tx, h *OwnedVideoExport, observation exporting.Observation, now string) error {
	output := observation.Published
	if output == nil {
		return nil
	}
	var project, digest string
	err := tx.QueryRowContext(ctx, `SELECT project_id,fingerprint FROM video_editor_asset_metadata WHERE asset_id=?`, output.ID).Scan(&project, &digest)
	if err == nil {
		if project != h.project || digest != observation.Output.SHA256 {
			return fault.New(409, "render_output_metadata_conflict", "成片素材元数据与原件回执不符")
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	return exportWriteOne(ctx, tx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'ready',?,?,'{}',0,?,?)`, output.ID, h.project, string(observation.Output.Probe), observation.Output.SHA256, now, now)
}
