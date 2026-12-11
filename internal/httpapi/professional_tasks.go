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

type ProfessionalController interface {
	CreateOperation(context.Context, string, string, exporting.OperationInput, func(context.Context) error) (exporting.Task, error)
	CancelExport(context.Context, string, string, string, func(context.Context) error) (exporting.Task, error)
}
type SegmentDownloads interface {
	Download(context.Context, string, string, string, func(context.Context) error) (*os.File, error)
}
type ProfessionalTasks struct {
	Downloads  SegmentDownloads
	Records    ProjectTaskHistory
	Controller ProfessionalController
}

func (a ProfessionalTasks) Install(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/video-editor/projects/{project}/segment-exports/{task}/reconcile", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		reconciler, ok := a.Controller.(interface {
			ReconcileTask(context.Context, string, string, string, func(context.Context) error) (exporting.Task, error)
		})
		if !ok {
			return fault.New(503, "reconcile_unavailable", "分段回执核对端口不可用")
		}
		result, err := reconciler.ReconcileTask(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))

	mux.HandleFunc("GET /v1/video-editor/projects/{project}/segment-exports/{task}/download", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		file, err := a.Downloads.Download(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), actor.Refresh)
		if err != nil {
			return err
		}
		defer func() { file.Close(); os.Remove(file.Name()) }()
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="video-segments.zip"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "video-segments.zip", time.Time{}, file)
		return nil
	}))

	mux.HandleFunc("POST /v1/video-editor/projects/{project}/assets/{asset}/bakes", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 8192)
		if err != nil {
			return err
		}
		task, err := a.Controller.CreateOperation(r.Context(), actor.OwnerID, r.PathValue("project"), exporting.OperationInput{Kind: "asset_bake", AssetID: r.PathValue("asset"), Body: raw}, actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, task)
		return nil
	}))

	for path, kind := range map[string]string{"clip-merges": "clip_merge", "segment-exports": "segment_export"} {
		base := "/v1/video-editor/projects/{project}/" + path
		mux.HandleFunc("POST "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			actor, err := apphost.Current(r.Context())
			if err != nil {
				return err
			}
			raw, err := jsonio.Decode[json.RawMessage](w, r, 1<<20)
			if err != nil {
				return err
			}
			task, err := a.Controller.CreateOperation(r.Context(), actor.OwnerID, r.PathValue("project"), exporting.OperationInput{Kind: kind, Body: raw}, actor.Refresh)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, task)
			return nil
		}))
		mux.HandleFunc("POST "+base+"/{task}/cancel", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			actor, err := apphost.Current(r.Context())
			if err != nil {
				return err
			}
			if _, err = a.Records.ProjectHistoricalTask(r.Context(), actor.OwnerID, r.PathValue("project"), kind, r.PathValue("task")); err != nil {
				return err
			}
			task, err := a.Controller.CancelExport(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), actor.Refresh)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, task)
			return nil
		}))
	}
}
