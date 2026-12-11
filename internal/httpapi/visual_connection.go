package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/segmenthandoff"
	"net/http"
)

type VisualConnection struct{ Client *segmenthandoff.Client }

func (a VisualConnection) Install(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/video-editor/visual-targets", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, e := apphost.Current(r.Context())
		if e != nil {
			return e
		}
		out, e := a.Client.List(r.Context(), p.OwnerID)
		if e != nil {
			return e
		}
		if e = p.Refresh(r.Context()); e != nil {
			return e
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /v1/video-editor/visual-connection", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, e := apphost.Current(r.Context())
		if e != nil {
			return e
		}
		if !p.Actor.Local || p.Actor.AuthKind != "session" {
			return fault.New(403, "local_session_required", "请通过本机剪辑账号连接视觉工坊")
		}
		in, e := jsonio.Decode[apphost.ConnectionReceipt](w, r, 64<<10)
		if e != nil {
			return e
		}
		if e = a.Client.Import(r.Context(), p.OwnerID, in, p.Refresh); e != nil {
			return e
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, map[string]bool{"connected": true})
		return nil
	}))
}
