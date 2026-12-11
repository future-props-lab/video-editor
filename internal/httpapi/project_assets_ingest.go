package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectAssetIngestor interface {
	Ready() error
	Upload(context.Context, string, string, contracts.OriginalDescription, *os.File, func(context.Context) error) ([]projectassets.Original, error)
	Copy(context.Context, string, string, projectassets.CopyQuery, func(context.Context) error) ([]projectassets.Original, error)
}
type ProjectAssetMediaReader interface {
	Media(context.Context, string, string) ([]json.RawMessage, error)
}

func (a ProjectAssets) installIngest(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects/{project}/assets"
	mux.HandleFunc("POST "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:write") {
			return fault.New(403, "forbidden", "当前授权不能写入项目素材")
		}
		if a.Submitter == nil || a.Records == nil {
			return fault.New(503, "video_asset_intake_unavailable", "本应用原生素材摄取尚未连接")
		}
		if err = a.Submitter.Ready(); err != nil {
			return err
		}
		source, description, cleanup, err := spoolProjectUpload(w, r, a.UploadTemporaryRoot)
		if err != nil {
			return err
		}
		defer cleanup()
		originals, err := a.Submitter.Upload(r.Context(), actor.OwnerID, r.PathValue("project"), description, source, actor.Refresh)
		if err != nil {
			return err
		}
		items, err := a.intakeAssets(r.Context(), actor.OwnerID, r.PathValue("project"), originals)
		if err != nil {
			return err
		}
		if len(items) != 1 {
			return fault.New(503, "asset_registration_unconfirmed", "上传素材登记回执数量不符")
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, items[0])
		return nil
	}))
	mux.HandleFunc("POST "+base+"/import", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:write") {
			return fault.New(403, "forbidden", "当前授权不能复制项目素材")
		}
		if a.Submitter == nil || a.Records == nil {
			return fault.New(503, "video_asset_intake_unavailable", "本应用原生素材摄取尚未连接")
		}
		if err = a.Submitter.Ready(); err != nil {
			return err
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 20<<10)
		if err != nil {
			return err
		}
		query, err := projectassets.ParseImport(raw)
		if err != nil {
			return err
		}
		originals, err := a.Submitter.Copy(r.Context(), actor.OwnerID, r.PathValue("project"), query, actor.Refresh)
		if err != nil {
			return err
		}
		items, err := a.intakeAssets(r.Context(), actor.OwnerID, r.PathValue("project"), originals)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
}
func (a ProjectAssets) intakeAssets(ctx context.Context, owner, project string, originals []projectassets.Original) ([]json.RawMessage, error) {
	rows, err := a.Records.Media(ctx, owner, project)
	if err != nil {
		return nil, err
	}
	requested := map[string]bool{}
	for _, original := range originals {
		requested[original.ID] = true
	}
	found := map[string]json.RawMessage{}
	for _, row := range rows {
		var identity struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(row, &identity) != nil {
			return nil, fault.New(503, "asset_registration_unconfirmed", "素材读取回执无效")
		}
		if requested[identity.ID] {
			if _, exists := found[identity.ID]; exists {
				return nil, fault.New(503, "asset_registration_unconfirmed", "素材读取身份重复")
			}
			found[identity.ID] = row
		}
	}
	out := make([]json.RawMessage, 0, len(originals))
	for _, original := range originals {
		row, exists := found[original.ID]
		if !exists {
			return nil, fault.New(503, "asset_registration_unconfirmed", "原件已接收但素材登记尚未确认")
		}
		out = append(out, row)
	}
	return out, nil
}
