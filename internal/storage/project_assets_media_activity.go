package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

// MediaActivity may also be called through mediaActivity inside the original
// source transaction. A future delete must not rely on an earlier HTTP read.
func (s *ProjectAssetIntakes) MediaActivity(ctx context.Context, owner, project, asset string) ([]projectassets.MediaBlocker, error) {
	return mediaActivity(ctx, s.db, owner, project, asset)
}

type mediaActivityQuery interface {
	query
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func mediaActivity(ctx context.Context, q mediaActivityQuery, owner, project, asset string) ([]projectassets.MediaBlocker, error) {
	if _, err := load(ctx, q, owner, project); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT t.id,t.kind,t.status,t.request_payload,n.phase,n.frozen,n.binding_sha256,n.nonce_sha256,d.owner_user_id,d.project_id,d.asset_id,d.historical FROM video_editor_tasks t LEFT JOIN video_go_media_attempts_v1 n ON n.task_id=t.id LEFT JOIN video_media_dispatches d ON d.task_id=t.id WHERE t.owner_user_id=? AND t.project_id=? AND (t.kind='media' OR n.task_id IS NOT NULL) ORDER BY t.created_at,t.id`, owner, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []projectassets.MediaBlocker{}
	terminal := func(state string) bool { return state == "completed" || state == "failed" || state == "cancelled" }
	for rows.Next() {
		var id, kind, status, payload string
		var phase, frozen, binding, nonce, dispatchOwner, dispatchProject, dispatchAsset sql.NullString
		var historical sql.NullBool
		if err = rows.Scan(&id, &kind, &status, &payload, &phase, &frozen, &binding, &nonce, &dispatchOwner, &dispatchProject, &dispatchAsset, &historical); err != nil {
			return nil, err
		}
		var decoded map[string]json.RawMessage
		assetID := ""
		if json.Unmarshal([]byte(payload), &decoded) == nil {
			_ = json.Unmarshal(decoded["assetId"], &assetID)
		}
		if _, err := projectassets.CanonicalCopy([]string{assetID}); err != nil {
			assetID = ""
		}
		blocker := projectassets.MediaBlocker{TaskID: id, AssetID: assetID, Status: status, Native: phase.Valid, ControllerPhase: phase.String}
		unknownBinding := false
		if phase.Valid {
			var plan projectassets.MediaPlan
			nonceBytes, nonceErr := hex.DecodeString(nonce.String)
			if !nonce.Valid || nonceErr != nil || len(nonceBytes) != 32 || kind != "media" || !frozen.Valid || !binding.Valid || json.Unmarshal([]byte(frozen.String), &plan) != nil || assetIntakeHash([]byte(frozen.String)) != binding.String || plan.ID != id || plan.Owner != owner || plan.Project != project || plan.Descriptor.AssetID != assetID || !dispatchOwner.Valid || dispatchOwner.String != owner || !dispatchProject.Valid || dispatchProject.String != project || !dispatchAsset.Valid || dispatchAsset.String != assetID || !historical.Valid || historical.Bool {
				unknownBinding = true
			} else if _, err := plan.Bytes(); err != nil {
				unknownBinding = true
			}
		}
		if unknownBinding {
			blocker.AssetID = ""
			blocker.ControllerPhase = "binding_unknown"
		} else if terminal(status) && (!phase.Valid || phase.String == status) {
			continue
		}
		if asset != "" && blocker.AssetID != "" && blocker.AssetID != asset {
			continue
		}
		out = append(out, blocker)
	}
	return out, rows.Err()
}
