package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectAssetVariants struct {
	Store           *ProjectAssetIntakes
	Originals       projectassets.OriginalReader
	Artifacts       *projectassets.MediaArtifacts
	Journal         *projectassets.ProjectAssetJournal
	Legacy          *projectassets.SourceMedia
	SourceOriginals sourceassets.SourceBindings
}

func variantColumn(variant string) string {
	switch variant {
	case "proxy":
		return "proxy_filename"
	case "thumbnail":
		return "thumbnail_filename"
	case "waveform":
		return "waveform_filename"
	}
	return ""
}
func (a ProjectAssetVariants) OpenVariant(ctx context.Context, owner, project, asset, variant string) (result projectassets.MediaVariant, problem error) {
	column := variantColumn(variant)
	if column == "" {
		return result, fault.New(404, "not_found", "派生文件不存在")
	}
	if a.Store == nil || a.Originals == nil || a.Artifacts == nil || a.Journal == nil {
		return result, fault.New(503, "video_media_unavailable", "媒体结果读取端口未连接")
	}
	if _, err := a.Store.Projects.Get(ctx, owner, project); err != nil {
		return result, err
	}
	var filename sql.NullString
	var fingerprint string
	if err := a.Store.db.QueryRowContext(ctx, `SELECT `+column+`,fingerprint FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, asset, project).Scan(&filename, &fingerprint); err != nil {
		if err == sql.ErrNoRows {
			return result, fault.New(404, "not_found", "当前项目素材不存在")
		}
		return result, err
	}
	if !filename.Valid || filename.String == "" {
		return result, fault.New(404, "not_found", "派生文件不存在")
	}
	rows, err := a.Store.db.QueryContext(ctx, `SELECT t.id FROM video_editor_tasks t JOIN video_media_dispatches d ON d.task_id=t.id JOIN video_go_media_attempts_v1 n ON n.task_id=t.id WHERE t.owner_user_id=? AND t.project_id=? AND t.kind='media' AND t.status='completed' AND d.owner_user_id=t.owner_user_id AND d.project_id=t.project_id AND d.asset_id=? AND d.historical=0 AND n.phase='completed' ORDER BY t.finished_at DESC,t.created_at DESC,t.id LIMIT 100`, owner, project, asset)
	if err != nil {
		return result, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		record, err := a.Journal.Read(ctx, "media-"+id)
		if err != nil {
			return result, err
		}
		handle, evidence, err := a.Store.readMediaEvidence(record.Raw)
		if err != nil {
			return result, err
		}
		o := evidence.Observation
		if handle.plan.ID != id || handle.plan.Owner != owner || handle.plan.Project != project || handle.plan.Descriptor.AssetID != asset || o.Status != "completed" || o.Artifact == nil {
			return result, fault.New(409, "media_binding_conflict", "派生文件与来源任务绑定不符")
		}
		descriptor, exists := o.Result.Variants[variant]
		if !exists || descriptor.Filename != filename.String || o.Result.Fingerprint != fingerprint {
			continue
		}
		expectedRecord, err := mediaObservationRecord(record.Raw, evidence)
		if err != nil {
			return result, err
		}
		check := func(checkCtx context.Context) error {
			if _, err := a.Store.Projects.Get(checkCtx, owner, project); err != nil {
				return err
			}
			if err := handle.check(checkCtx, a.Store.db, "completed"); err != nil {
				return err
			}
			var stored, currentFingerprint string
			var currentName sql.NullString
			if err := a.Store.db.QueryRowContext(checkCtx, `SELECT observation FROM video_go_media_attempts_v1 WHERE task_id=?`, id).Scan(&stored); err != nil {
				return err
			}
			if stored != expectedRecord {
				return fault.New(409, "media_observation_conflict", "派生文件回执已变化")
			}
			if err := a.Store.db.QueryRowContext(checkCtx, `SELECT `+column+`,fingerprint FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, asset, project).Scan(&currentName, &currentFingerprint); err != nil {
				return err
			}
			if !currentName.Valid || currentName.String != descriptor.Filename || currentFingerprint != o.Result.Fingerprint {
				return fault.New(409, "media_scope_changed", "当前素材派生信息已变化")
			}
			original, metadata, err := a.Originals.Content(checkCtx, owner, asset)
			if err != nil {
				return err
			}
			if original == nil {
				return fault.New(503, "assets_unavailable", "原件描述符未确认")
			}
			original.Close()
			d := handle.plan.Descriptor
			if metadata.ID != asset || metadata.OwnerID != owner || !metadata.VideoProjectID.Valid || metadata.VideoProjectID.String != project || metadata.ProjectID.Valid || metadata.GalgameProjectID.Valid || metadata.MotionProjectID.Valid || metadata.OriginalFilename != d.Filename || metadata.Kind != d.Kind || metadata.MIMEType != d.MIME || metadata.ByteSize != d.ByteSize {
				return fault.New(409, "media_scope_changed", "派生原件范围已变化")
			}
			return nil
		}
		if err = check(ctx); err != nil {
			return result, err
		}
		file, err := a.Artifacts.Open(ctx, handle.plan, o.Result, *o.Artifact, variant)
		if err != nil {
			return result, err
		}
		result = projectassets.MediaVariant{File: file, Descriptor: descriptor, Check: check}
		return result, nil
	}
	if a.Legacy != nil && a.SourceOriginals != nil {
		binding, err := a.SourceOriginals.LookupSourceOriginal(ctx, owner, asset)
		if err != nil {
			return result, err
		}
		check := func(ctx context.Context) error {
			if _, err := a.Store.Projects.Get(ctx, owner, project); err != nil {
				return err
			}
			var name sql.NullString
			var current string
			if err := a.Store.db.QueryRowContext(ctx, `SELECT `+column+`,fingerprint FROM video_editor_asset_metadata WHERE asset_id=? AND project_id=?`, asset, project).Scan(&name, &current); err != nil {
				return err
			}
			if !name.Valid || name.String != filename.String || current != fingerprint {
				return fault.New(409, "media_scope_changed", "当前素材派生信息已变化")
			}
			actual, err := a.SourceOriginals.LookupSourceOriginal(ctx, owner, asset)
			if err != nil {
				return err
			}
			if actual != binding {
				return fault.New(409, "media_scope_changed", "历史原件绑定已变化")
			}
			file, record, err := a.Originals.Content(ctx, owner, asset)
			if err != nil {
				return err
			}
			if file == nil {
				return fault.New(503, "assets_unavailable", "原件描述符未确认")
			}
			file.Close()
			if record.ID != asset || record.OwnerID != owner || !record.VideoProjectID.Valid || record.VideoProjectID.String != project {
				return fault.New(409, "media_scope_changed", "历史派生原件范围已变化")
			}
			return nil
		}
		return a.Legacy.Open(ctx, owner, project, asset, variant, filename.String, fingerprint, binding.SHA256, check)
	}
	return result, fault.New(503, "video_media_variant_unavailable", "原派生文件的本应用处理回执尚未迁入，保留原数据供核对")
}
