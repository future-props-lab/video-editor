package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"net/http"
	"slices"
)

type ProjectAssetRetrier interface {
	Retry(context.Context, string, string, string, func(context.Context) error) ([]projectassets.Original, error)
}

func (a ProjectAssets) installRetry(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/video-editor/projects/{project}/assets/{asset}/proxy/retry", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:write") {
			return fault.New(403, "forbidden", "当前授权不能重试素材处理")
		}
		if a.Retry == nil || a.Records == nil {
			return fault.New(503, "video_media_unavailable", "原生素材处理尚未连接")
		}
		originals, err := a.Retry.Retry(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("asset"), actor.Refresh)
		if err != nil {
			return err
		}
		items, err := a.intakeAssets(r.Context(), actor.OwnerID, r.PathValue("project"), originals)
		if err != nil {
			return err
		}
		if len(items) != 1 {
			return fault.New(503, "asset_registration_unconfirmed", "素材处理回执数量不符")
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, items[0])
		return nil
	}))
}
