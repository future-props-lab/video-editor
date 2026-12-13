package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/projecthttp"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/project"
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
		err = p.Remover.RemoveProject(r.Context(), actor.OwnerID, r.PathValue("project"), expected, actor.Refresh)
		return projecthttp.WriteDeletion(w, r, actor, err)
	}))
	projects := projecthttp.Collection[project.Project, project.CreateInput, project.PatchInput]{
		Repository: p.Service.Repository,
		Service:    p.Service,
	}
	mux.HandleFunc("GET "+base, endpoint(projects.List))
	mux.HandleFunc("POST "+base, endpoint(projects.Create))
	mux.HandleFunc("GET "+base+"/{project}", endpoint(projects.Get))
	mux.HandleFunc("PATCH "+base+"/{project}", endpoint(projects.Patch))
	mux.HandleFunc("GET "+base+"/{project}/timeline", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		out, err := p.Service.Repository.Timeline(r.Context(), actor.OwnerID, r.PathValue("project"))
		return projecthttp.WriteRead(w, r, actor, out, err)
	}))
}
