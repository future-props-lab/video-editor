package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
)

type ProjectAssetDescriptor interface {
	Describe(context.Context, string, string) (assets.Asset, error)
}
type ProjectAssetChanges struct {
	Projects  *Projects
	Originals ProjectAssetDescriptor
}

func (s ProjectAssetChanges) original(ctx context.Context, owner, projectID, asset string) (assets.Asset, error) {
	if s.Projects == nil || s.Projects.References == nil || s.Originals == nil {
		return assets.Asset{}, fault.New(503, "asset_changes_unavailable", "素材变更端口未连接")
	}
	if _, err := s.Projects.Get(ctx, owner, projectID); err != nil {
		return assets.Asset{}, err
	}
	a, err := s.Originals.Describe(ctx, owner, asset)
	if err != nil {
		return a, err
	}
	if a.OwnerID != owner || a.ID != asset || !a.VideoProjectID.Valid || a.VideoProjectID.String != projectID || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
		return a, fault.New(404, "not_found", "素材不存在")
	}
	return a, nil
}
func assetMetadata(ctx context.Context, q sqlite.RowQuery, projectID, asset string) (map[string]any, int64, error) {
	rows, err := sqlite.JSONRows(ctx, q, `SELECT * FROM video_editor_asset_metadata WHERE project_id=? AND asset_id=?`, map[string]bool{"probe": true, "default_effects": true}, projectID, asset)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) != 1 {
		return nil, 0, fault.New(404, "not_found", "素材不存在")
	}
	revision, ok := rows[0]["revision"].(int64)
	if !ok || revision < 0 {
		return nil, 0, fault.New(409, "revision_conflict", "素材修订无效，请保留原记录核对")
	}
	return rows[0], revision, nil
}
func assetRevision(expected json.Number, current int64, snapshot json.RawMessage) error {
	if n, err := strconv.ParseInt(expected.String(), 10, 64); err == nil {
		return fault.Revision(n, current, snapshot)
	}
	return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "素材状态已更新", Current: snapshot, CurrentRevision: &current}
}
func assetFresh(ctx context.Context, fresh func(context.Context) error) error {
	if fresh == nil {
		return fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	return fresh(ctx)
}
func (s ProjectAssetChanges) prepare(ctx context.Context, owner string, c assets.ReferenceChange) (retention.Prepared, error) {
	p, err := s.Projects.References.Prepare(ctx, owner, c)
	if err != nil && p.Owner != "" {
		s.Projects.References.AbortUnused(p)
	} // This unique request has not entered business SQL.
	return p, err
}
func assetChangeResult(err error) error {
	var uncertain *sqlite.CommitError
	if errors.As(err, &uncertain) {
		return fault.New(503, "asset_change_unconfirmed", "素材变更结果尚未确认，请读取原记录后核对")
	}
	return err
}
func (s ProjectAssetChanges) PatchAsset(ctx context.Context, owner, projectID, asset string, input contracts.AssetPatch, fresh func(context.Context) error) (json.RawMessage, error) {
	input, err := input.Validated()
	if err != nil {
		return nil, err
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return nil, err
	}
	original, err := s.original(ctx, owner, projectID, asset)
	if err != nil {
		return nil, err
	}
	if input.HasChroma() && original.Kind != "image" && original.Kind != "video" {
		return nil, fault.New(422, "invalid_kind", "只有视频和图片素材可以设置抠像默认效果")
	}
	row, revision, err := assetMetadata(ctx, s.Projects.db, projectID, asset)
	if err != nil {
		return nil, err
	}
	snapshot, err := assetOutput(projectID, original, row)
	if err != nil {
		return nil, err
	}
	if input.Expected.String() != strconv.FormatInt(revision, 10) {
		return nil, assetRevision(input.Expected, revision, snapshot)
	}
	if revision == math.MaxInt64 {
		return nil, fault.New(422, "invalid_resource_revision", "素材修订超出可写范围")
	}
	var prepared *retention.Prepared
	if input.DisplayName != nil {
		change, err := project.FileMutationChange(uuid.New().String(), asset, revision, project.FileMutation{Project: projectID, DisplayName: input.DisplayName})
		if err != nil {
			return nil, err
		}
		p, err := s.prepare(ctx, owner, change)
		if err != nil {
			return nil, err
		}
		prepared = &p
	}
	abort := func() {
		if prepared != nil {
			s.Projects.References.AbortUnused(*prepared)
		}
	}
	if err = assetFresh(ctx, fresh); err != nil {
		abort()
		return nil, err
	}
	var result json.RawMessage
	err = sqlite.Transaction(ctx, s.Projects.db, func(tx *sql.Tx) error {
		if _, err := load(ctx, tx, owner, projectID); err != nil {
			return err
		}
		row, current, err := assetMetadata(ctx, tx, projectID, asset)
		if err != nil {
			return err
		}
		if current != revision {
			snapshot, err := assetOutput(projectID, original, row)
			if err != nil {
				return err
			}
			return assetRevision(input.Expected, current, snapshot)
		}
		now := stamp()
		if input.Effects != nil {
			if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET default_effects=?,revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND revision=?`, string(input.Effects), now, asset, projectID, revision); err != nil {
				return err
			}
			row["default_effects"] = json.RawMessage(append([]byte{}, input.Effects...))
		} else {
			if err = projectAssetWriteOne(ctx, tx, `UPDATE video_editor_asset_metadata SET revision=revision+1,updated_at=? WHERE asset_id=? AND project_id=? AND revision=?`, now, asset, projectID, revision); err != nil {
				return err
			}
		}
		row["revision"] = revision + 1
		if input.DisplayName != nil {
			original.DisplayName = *input.DisplayName
		}
		result, err = assetOutput(projectID, original, row)
		if err != nil {
			return err
		}
		if prepared != nil {
			return s.Projects.References.Record(ctx, tx, *prepared, revision+1, false)
		}
		return nil
	})
	if err != nil {
		var uncertain *sqlite.CommitError
		if !errors.As(err, &uncertain) {
			abort()
		}
		return nil, assetChangeResult(err)
	}
	if prepared != nil {
		if err = s.Projects.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
			return nil, fault.New(503, "asset_change_unconfirmed", "素材变更已保存，原件回执仍待确认")
		}
	}
	return result, nil
}
