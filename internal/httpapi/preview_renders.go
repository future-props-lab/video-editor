package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"net/http"
	"os"
	"time"
)

type PreviewRecords interface {
	PreviewTask(context.Context, string, string, string) (json.RawMessage, error)
	PreviewOutput(context.Context, string, string, string) (exporting.Output, error)
	ClearPreviews(context.Context, string, string, func(context.Context) error) error
	Previews(context.Context, string, string) ([]json.RawMessage, error)
}
type PreviewCache interface {
	ReadCache(context.Context, string, exporting.Output) (*os.File, error)
}
type PreviewRenders struct {
	Records    PreviewRecords
	Controller ProfessionalController
	Cache      PreviewCache
}

func (a PreviewRenders) Install(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects/{project}/preview/renders"
	mux.HandleFunc("POST "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 8192)
		if err != nil {
			return err
		}
		task, err := a.Controller.CreateOperation(r.Context(), actor.OwnerID, r.PathValue("project"), exporting.OperationInput{Kind: "preview_render", Body: raw}, actor.Refresh)
		if err != nil {
			return err
		}
		result, err := a.Records.PreviewTask(r.Context(), actor.OwnerID, r.PathValue("project"), task.ID)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/{task}/cancel", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if _, err = a.Records.PreviewTask(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task")); err != nil {
			return err
		}
		if _, err = a.Controller.CancelExport(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), actor.Refresh); err != nil {
			return err
		}
		result, err := a.Records.PreviewTask(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("DELETE "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		items, err := a.Records.Previews(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		for _, raw := range items {
			var task exporting.Task
			json.Unmarshal(raw, &task)
			if task.Status == "queued" || task.Status == "running" {
				if _, err = a.Controller.CancelExport(r.Context(), actor.OwnerID, r.PathValue("project"), task.ID, actor.Refresh); err != nil {
					return err
				}
			}
		}
		if err = a.Records.ClearPreviews(r.Context(), actor.OwnerID, r.PathValue("project"), actor.Refresh); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{task}/media", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		out, err := a.Records.PreviewOutput(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"))
		if err != nil {
			return err
		}
		if a.Cache == nil {
			return fault.New(503, "video_preview_unavailable", "预览缓存不可用")
		}
		file, err := a.Cache.ReadCache(r.Context(), r.PathValue("task"), out)
		if err != nil {
			return fault.New(409, "preview_receipt_invalid", "预览缓存字节未通过核对")
		}
		defer file.Close()
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		if _, err = a.Records.PreviewOutput(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task")); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", `"`+out.SHA256+`"`)
		http.ServeContent(w, r, "preview.mp4", time.Time{}, file)
		return nil
	}))
}
