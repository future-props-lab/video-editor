package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
	"net/http"
	"strconv"
)

type ProjectRemover interface {
	RemoveProject(context.Context, string, string, int64, func(context.Context) error) error
}
type Projects struct {
	Service project.Service
	Remover ProjectRemover
}

func endpoint(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			fault.WriteProblem(w, r, err)
		}
	}
}
func (p Projects) Install(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects"
	mux.HandleFunc("DELETE "+base+"/{project}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		expected, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
		if err != nil || expected < 0 {
			return fault.New(422, "validation_error", "需要项目版本")
		}
		if p.Remover == nil {
			return fault.New(503, "project_removal_unavailable", "项目删除暂不可用")
		}
		if err = p.Remover.RemoveProject(r.Context(), actor.OwnerID, r.PathValue("project"), expected, actor.Refresh); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
	mux.HandleFunc("GET "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		items, err := p.Service.Repository.List(r.Context(), actor.OwnerID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("POST "+base, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[project.CreateInput](w, r, 4096)
		if err != nil {
			return err
		}
		request, err := operations.ProjectRequestID(r.Header)
		if err != nil {
			return err
		}
		if request == "" {
			request = uuid.NewString()
		}
		out, err := p.Service.Create(r.Context(), actor.OwnerID, request, input, actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{project}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		out, err := p.Service.Repository.Get(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("PATCH "+base+"/{project}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[project.PatchInput](w, r, 4096)
		if err != nil {
			return err
		}
		out, err := p.Service.Patch(r.Context(), actor.OwnerID, r.PathValue("project"), input, actor.Refresh)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{project}/timeline", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		out, err := p.Service.Repository.Timeline(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
