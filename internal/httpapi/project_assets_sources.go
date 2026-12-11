package httpapi

import (
	"context"
	"net/http"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectAssetSourceReader interface {
	ProjectAssetSources(context.Context, string) ([]projectassets.Source, error)
}

// ProjectAssets owns the existing Video project-asset API. Only installed,
// verified ports are exposed; this read route starts no intake or media task.
type ProjectAssets struct {
	Sources             ProjectAssetSourceReader
	Variants            ProjectAssetVariantReader
	Submitter           ProjectAssetIngestor
	Retry               ProjectAssetRetrier
	Changes             ProjectAssetChanger
	Records             ProjectAssetMediaReader
	UploadTemporaryRoot string
}

func (a ProjectAssets) Install(mux *http.ServeMux) {
	a.installVariants(mux)
	a.installIngest(mux)
	a.installRetry(mux)
	a.installChanges(mux)
	mux.HandleFunc("GET /v1/video-editor/import-sources", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(actor.Actor.Scopes, "studio:private_read") {
			return fault.New(403, "forbidden", "当前授权不能读取项目素材来源")
		}
		if a.Sources == nil {
			return fault.New(503, "assets_unavailable", "本应用素材来源端口未连接")
		}
		sources, err := a.Sources.ProjectAssetSources(r.Context(), actor.OwnerID)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": sources})
		return nil
	}))
}
