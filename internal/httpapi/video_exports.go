package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type VideoExportRecords interface {
	ExportPreview(context.Context, string, string, exporting.PreviewInput) (exporting.Preview, error)
	ExportTask(context.Context, string, string, string) (exporting.Task, error)
	ExportTasks(context.Context, string, string) ([]exporting.Task, error)
}
type VideoExportSubmitter interface {
	CreateExport(context.Context, string, string, exporting.CreateInput, func(context.Context) error) (exporting.Task, error)
}
type VideoExportCanceller interface {
	CancelExport(context.Context, string, string, string, func(context.Context) error) (exporting.Task, error)
}

// VideoExports keeps submission separate from database admission. Without an
// owned executor+publisher, it refuses submission rather than leaving fake work.
type VideoExportRemover interface {
	RemoveRender(context.Context, string, string, string, int64, func(context.Context) error) error
}
type VideoExports struct {
	Remover   VideoExportRemover
	Records   VideoExportRecords
	Submitter VideoExportSubmitter
	Canceller VideoExportCanceller
}

func (a VideoExports) Install(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects/{project}/renders"
	mux.HandleFunc("DELETE "+base+"/{task}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		expected, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
		if err != nil || expected < 0 {
			return fault.New(422, "validation_error", "需要成片任务版本")
		}
		if a.Remover == nil {
			return fault.New(503, "video_render_unavailable", "成片删除暂不可用")
		}
		if err = a.Remover.RemoveRender(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), expected, actor.Refresh); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
	mux.HandleFunc("POST "+base+"/preflight", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 16384)
		if err != nil {
			return err
		}
		input, err := exporting.ParsePreview(raw)
		if err != nil {
			return err
		}
		result, err := a.Records.ExportPreview(r.Context(), actor.OwnerID, r.PathValue("project"), input)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		items, err := a.Records.ExportTasks(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{task}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		task, err := a.Records.ExportTask(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"))
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, task)
		return nil
	}))
	mux.HandleFunc("POST "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if a.Submitter == nil {
			return fault.New(503, "video_render_unavailable", "成片任务控制器与发布端口尚未连接")
		}
		raw, err := jsonio.Decode[json.RawMessage](w, r, 16384)
		if err != nil {
			return err
		}
		input, err := exporting.ParseCreate(raw)
		if err != nil {
			return err
		}
		result, err := a.Submitter.CreateExport(r.Context(), actor.OwnerID, r.PathValue("project"), input, actor.Refresh)
		if err != nil {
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
		if a.Canceller == nil {
			return fault.New(503, "video_render_unavailable", "成片取消需由原控制器核对")
		}
		result, err := a.Canceller.CancelExport(r.Context(), actor.OwnerID, r.PathValue("project"), r.PathValue("task"), actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
