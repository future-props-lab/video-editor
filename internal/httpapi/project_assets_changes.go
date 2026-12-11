package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type ProjectAssetChanger interface {
	PatchAsset(context.Context, string, string, string, contracts.AssetPatch, func(context.Context) error) (json.RawMessage, error)
	RemoveAsset(context.Context, string, string, string, func(context.Context) error) error
}

func (a ProjectAssets) installChanges(mux *http.ServeMux) {
	const path = "/v1/video-editor/projects/{project}/assets/{asset}"
	mux.HandleFunc("PATCH "+path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:write") {
			return fault.New(403, "forbidden", "当前授权不能修改项目素材")
		}
		if a.Changes == nil {
			return fault.New(503, "asset_changes_unavailable", "素材变更端口未连接")
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 64<<10)
		if err != nil {
			return err
		}
		input, err := contracts.ParseAssetPatch(raw)
		if err != nil {
			return err
		}
		out, err := a.Changes.PatchAsset(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("asset"), input, actor.Refresh)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("DELETE "+path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:write") {
			return fault.New(403, "forbidden", "当前授权不能删除项目素材")
		}
		if a.Changes == nil {
			return fault.New(503, "asset_changes_unavailable", "素材变更端口未连接")
		}
		if err = a.Changes.RemoveAsset(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("asset"), actor.Refresh); err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
}
