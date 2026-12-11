package httpapi

import (
	"context"
	"mime"
	"net/http"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectAssetVariantReader interface {
	OpenVariant(context.Context, string, string, string, string) (projectassets.MediaVariant, error)
}

func (a ProjectAssets) installVariants(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/video-editor/projects/{project}/assets/{asset}/{variant}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:private_read") {
			return fault.New(403, "forbidden", "当前授权不能读取素材派生文件")
		}
		variant := r.PathValue("variant")
		if variant != "proxy" && variant != "thumbnail" && variant != "waveform" {
			return fault.New(404, "not_found", "派生文件不存在")
		}
		if a.Variants == nil {
			return fault.New(503, "video_media_unavailable", "本应用媒体读取端口未连接")
		}
		result, err := a.Variants.OpenVariant(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("asset"), variant)
		if err != nil {
			return err
		}
		if result.File == nil {
			return fault.New(503, "video_media_unavailable", "媒体文件回执未确认")
		}
		defer result.File.Close()
		if result.Check == nil {
			return fault.New(503, "video_media_unavailable", "媒体文件范围复核端口未连接")
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		if err = result.Check(r.Context()); err != nil {
			return err
		}
		info, err := result.File.Stat()
		if err != nil {
			return err
		}
		if info.Size() != result.Descriptor.ByteSize {
			return fault.New(409, "media_content_changed", "媒体文件容量已变化")
		}
		w.Header().Set("Content-Type", result.Descriptor.MIME)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": result.Descriptor.Filename}))
		w.Header().Set("ETag", `"`+result.Descriptor.SHA256+`"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, result.Descriptor.Filename, info.ModTime(), result.File)
		return nil
	}))
}
