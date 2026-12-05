package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"

	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// VideoPublicationRepository writes only the explicitly supplied application
// Assets component DB. Construction checks its original migration ledger; it
// discovers no Core/other-app DB and never creates an empty replacement store.
type VideoPublicationRepository struct{ db *sql.DB }

func NewVideoPublicationRepository(ctx context.Context, db *sql.DB) (*VideoPublicationRepository, error) {
	if db == nil {
		return nil, fault.New(503, "assets_unavailable", "本应用原件账本未连接")
	}
	if err := assets.Check(ctx, db); err != nil {
		return nil, err
	}
	return &VideoPublicationRepository{db}, nil
}
func priorVideoPublication(ctx context.Context, q query, scope exporting.StageRequest) (*exporting.PublishedFile, error) {
	var project, digest, raw string
	err := q.QueryRowContext(ctx, `SELECT project_id,fingerprint,result FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, scope.Owner, scope.RequestID).Scan(&project, &digest, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if project != scope.Project || digest != scope.SHA256 {
		return nil, fault.New(409, "request_id_conflict", "同一发布请求不能更换项目或原件")
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(raw)))
	decoder.DisallowUnknownFields()
	var records []exporting.PublishedFile
	if decoder.Decode(&records) != nil || len(records) != 1 {
		return nil, fault.New(409, "video_output_receipt_invalid", "原成片写入回执无效，请保留后核对")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, fault.New(409, "video_output_receipt_invalid", "原成片写入回执无效，请保留后核对")
	}
	record := records[0]
	if record.ID == "" || record.OriginalFilename == "" || record.MIME != scope.MIME || record.Kind != "video" || record.ByteSize != scope.ByteSize || record.Revision < 0 || record.CreatedAt == "" {
		return nil, fault.New(409, "video_output_receipt_invalid", "原成片写入回执与描述不符")
	}
	return &record, nil
}
func (r *VideoPublicationRepository) Prior(ctx context.Context, scope exporting.StageRequest) (*exporting.PublishedFile, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	return priorVideoPublication(ctx, r.db, scope)
}
func videoProjectWritable(ctx context.Context, tx *sql.Tx, owner, project string) error {
	var id string
	var deleted bool
	err := tx.QueryRowContext(ctx, `SELECT id,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='video' AND resource_kind='project' AND resource_id=?`, owner, project).Scan(&id, &deleted)
	if err == sql.ErrNoRows {
		return fault.New(503, "video_project_unverified", "项目文件范围尚未核验")
	}
	if err != nil {
		return err
	}
	if deleted {
		return fault.New(404, "not_found", "剪辑项目已删除")
	}
	var pending bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND expected_resource_revision>=0)`, owner, id).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return fault.New(409, "video_project_deletion_pending", "剪辑项目正在删除")
	}
	return nil
}
func (r *VideoPublicationRepository) Publish(ctx context.Context, scope exporting.StageRequest, record assets.Asset) (result exporting.PublishedFile, created bool, err error) {
	if err = scope.Validate(); err != nil {
		return result, false, &exporting.PublicationRollback{Cause: err}
	}
	if err = exporting.ValidatePublicationRecord(scope, record); err != nil {
		return result, false, &exporting.PublicationRollback{Cause: err}
	}
	err = sqlite.Transaction(ctx, r.db, func(tx *sql.Tx) error {
		prior, err := priorVideoPublication(ctx, tx, scope)
		if err != nil {
			return err
		}
		if prior != nil {
			result = *prior
			return nil
		}
		if err = videoProjectWritable(ctx, tx, scope.Owner, scope.Project); err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO visual_assets(id,owner_user_id,video_editor_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'video',?,?,0,?,?)`, record.ID, record.OwnerID, record.VideoProjectID.String, record.OriginalFilename, record.DisplayName, record.StorageKey, record.StorageVersion, record.MIMEType, record.ByteSize, record.CreatedAt, record.UpdatedAt); err != nil {
			return err
		}
		result = exporting.Published(record)
		body, err := json.Marshal([]exporting.PublishedFile{result})
		if err != nil {
			return err
		}
		if err = exportWriteOne(ctx, tx, `INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)`, scope.Owner, scope.RequestID, scope.Project, scope.SHA256, string(body)); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		var unknown *sqlite.CommitError
		if !errors.As(err, &unknown) {
			err = &exporting.PublicationRollback{Cause: err}
		}
		return exporting.PublishedFile{}, false, err
	}
	return result, created, nil
}
