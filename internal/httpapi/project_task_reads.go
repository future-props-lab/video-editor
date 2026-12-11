package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"net/http"
)

type ProjectTaskHistory interface {
	ProjectTaskHistory(context.Context, string, string, string) ([]exporting.Task, error)
	ProjectHistoricalTask(context.Context, string, string, string, string) (exporting.Task, error)
}
type ProjectTaskReads struct{ Records ProjectTaskHistory }

func (a ProjectTaskReads) Install(mux *http.ServeMux) {
	for path, kind := range map[string]string{"clip-merges": "clip_merge", "segment-exports": "segment_export", "asset-bakes": "asset_bake"} {
		base := "/v1/video-editor/projects/{project}/" + path
		if kind != "asset_bake" {
			mux.HandleFunc("GET "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				actor, err := apphost.Current(r.Context())
				if err != nil {
					return err
				}
				items, err := a.Records.ProjectTaskHistory(r.Context(), actor.OwnerID, r.PathValue("project"), kind)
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
		mux.HandleFunc("GET "+base+"/{task}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			actor, err := apphost.Current(r.Context())
			if err != nil {
				return err
			}
			task, err := a.Records.ProjectHistoricalTask(r.Context(), actor.OwnerID, r.PathValue("project"), kind, r.PathValue("task"))
			if err != nil {
				return err
			}
			if err = actor.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, task)
			return nil
		}))
	}
}
