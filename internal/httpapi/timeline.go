package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
	timelinecase "github.com/future-props-lab/video-editor/internal/usecase/timeline"
)

type Timeline struct{ Service timelinecase.Service }

func (api Timeline) Install(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/video-editor/projects/{project}/timeline/operations", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 8<<20)
		if err != nil {
			return err
		}
		batch, err := document.DecodeBatch(raw)
		if err != nil {
			return err
		}
		result, err := api.Service.Execute(r.Context(), actor.OwnerID, r.PathValue("project"), batch, actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
