package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/project"
	"net/http"
	"strings"
)

// Deleted projects keep private source receipts for recovery; every public
// project route rejects their tombstone before entering its handler.
func ProjectAccess(next http.Handler, records interface {
	Get(context.Context, string, string) (project.Project, error)
}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/v1/video-editor/projects/"
		if strings.HasPrefix(r.URL.Path, prefix) {
			id := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")[0]
			if id != "snapshot-imports" && id != "" {
				actor, err := apphost.Current(r.Context())
				if err == nil {
					_, err = records.Get(r.Context(), actor.OwnerID, id)
				}
				if err != nil {
					fault.WriteProblem(w, r, err)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
