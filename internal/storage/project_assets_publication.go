package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectAssetPublication struct{ files *sql.DB }

func NewProjectAssetPublication(ctx context.Context, files *sql.DB) (*ProjectAssetPublication, error) {
	if files == nil {
		return nil, fault.New(503, "assets_unavailable", "本应用原件账本未连接")
	}
	if err := assets.Check(ctx, files); err != nil {
		return nil, err
	}
	return &ProjectAssetPublication{files}, nil
}
func priorProjectAssetPublication(ctx context.Context, q query, scope projectassets.PublicationScope) ([]projectassets.Original, error) {
	var project, fingerprint, raw string
	err := q.QueryRowContext(ctx, `SELECT project_id,fingerprint,result FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, scope.Owner, scope.RequestID).Scan(&project, &fingerprint, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if project != scope.Project || fingerprint != scope.Fingerprint {
		return nil, fault.New(409, "request_id_conflict", "同一素材请求不能更换项目或描述")
	}
	return projectassets.ParseOriginals([]byte(raw), scope.ExpectedCount)
}
func (r *ProjectAssetPublication) Prior(ctx context.Context, scope projectassets.PublicationScope) ([]projectassets.Original, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	return priorProjectAssetPublication(ctx, r.files, scope)
}
func projectAssetWriteOne(ctx context.Context, tx *sql.Tx, statement string, args ...any) error {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(503, "asset_write_unconfirmed", "素材或回执写入未确认")
	}
	return nil
}
func (r *ProjectAssetPublication) Publish(ctx context.Context, scope projectassets.PublicationScope, candidates []projectassets.Candidate) (originals []projectassets.Original, created bool, problem error) {
	if err := scope.Validate(); err != nil {
		return nil, false, &projectassets.PublicationRollback{Cause: err}
	}
	if len(candidates) != scope.ExpectedCount {
		return nil, false, &projectassets.PublicationRollback{Cause: fault.New(409, "asset_publication_count_conflict", "原件准备数量与摄取不符")}
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if err := projectassets.ValidateCandidate(scope, candidate); err != nil {
			return nil, false, &projectassets.PublicationRollback{Cause: err}
		}
		if seen[candidate.Record.ID] {
			return nil, false, &projectassets.PublicationRollback{Cause: fault.New(409, "asset_publication_count_conflict", "原件准备身份重复")}
		}
		if seen["key:"+candidate.Record.StorageKey] {
			return nil, false, &projectassets.PublicationRollback{Cause: fault.New(409, "asset_publication_count_conflict", "原件准备存储身份重复")}
		}
		seen[candidate.Record.ID] = true
		seen["key:"+candidate.Record.StorageKey] = true
	}
	problem = sqlite.Transaction(ctx, r.files, func(tx *sql.Tx) error {
		prior, err := priorProjectAssetPublication(ctx, tx, scope)
		if err != nil {
			return err
		}
		if prior != nil {
			originals = prior
			return nil
		}
		// This is the provider's one existing project-file deletion fence, shared
		// with export publication rather than another approximation of its rules.
		if err = videoProjectWritable(ctx, tx, scope.Owner, scope.Project); err != nil {
			return err
		}
		result := make([]projectassets.Original, 0, len(candidates))
		for _, candidate := range candidates {
			a := candidate.Record
			if err = projectAssetWriteOne(ctx, tx, `INSERT INTO visual_assets(id,owner_user_id,video_editor_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,0,?,?)`, a.ID, a.OwnerID, a.VideoProjectID.String, a.OriginalFilename, a.DisplayName, a.StorageKey, a.StorageVersion, a.Kind, a.MIMEType, a.ByteSize, a.CreatedAt, a.UpdatedAt); err != nil {
				return err
			}
			result = append(result, projectassets.OriginalFrom(a))
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if _, err = projectassets.ParseOriginals(raw, scope.ExpectedCount); err != nil {
			return err
		}
		if err = projectAssetWriteOne(ctx, tx, `INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)`, scope.Owner, scope.RequestID, scope.Project, scope.Fingerprint, string(raw)); err != nil {
			return err
		}
		originals = result
		created = true
		return nil
	})
	if problem != nil {
		var uncertain *sqlite.CommitError
		if !errors.As(problem, &uncertain) {
			problem = &projectassets.PublicationRollback{Cause: problem}
		}
		return nil, false, problem
	}
	return originals, created, nil
}
