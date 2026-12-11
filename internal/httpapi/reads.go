package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	"net/http"
	"strconv"
)

type EditorReadModel interface {
	Media(context.Context, string, string) ([]json.RawMessage, error)
	Previews(context.Context, string, string) ([]json.RawMessage, error)
	TimelineSnapshot(context.Context, string, string) (project.Timeline, error)
}
type FrameRenderer interface {
	Frame(context.Context, string, string, document.Document, int64, int, string) ([]byte, error)
}
type Reads struct {
	Records  EditorReadModel
	Renderer FrameRenderer
}

func (a Reads) Install(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects/{project}"
	for _, kind := range []string{"assets", "preview/renders"} {
		mux.HandleFunc("GET "+base+"/"+kind, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := apphost.Current(r.Context())
			if err != nil {
				return err
			}
			var items []json.RawMessage
			if kind == "assets" {
				items, err = a.Records.Media(r.Context(), p.OwnerID, r.PathValue("project"))
			} else {
				items, err = a.Records.Previews(r.Context(), p.OwnerID, r.PathValue("project"))
			}
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]any{"items": items})
			return nil
		}))
	}
	mux.HandleFunc("GET "+base+"/preview/frame", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		q := r.URL.Query()
		revision, err := strconv.ParseInt(q.Get("revision"), 10, 64)
		if err != nil || revision < 0 {
			return fault.New(422, "validation_error", "需要时间轴版本")
		}
		timeUS, err := strconv.ParseInt(q.Get("timeUs"), 10, 64)
		if err != nil || timeUS < 0 {
			return fault.New(422, "validation_error", "需要精确预览时间")
		}
		width := 960
		if q.Get("width") != "" {
			width, err = strconv.Atoi(q.Get("width"))
			if err != nil {
				return fault.New(422, "validation_error", "预览尺寸无效")
			}
		}
		timeline, err := a.Records.TimelineSnapshot(r.Context(), p.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if timeline.Revision != revision {
			return fault.Revision(revision, timeline.Revision, map[string]any{"revision": timeline.Revision, "document": timeline.Document})
		}
		doc, err := document.Normalize(timeline.Document)
		if err != nil {
			return err
		}
		var data []byte
		if !doc.HasClips() || a.Renderer == nil {
			data, err = doc.EmptyFrame(timeUS, width, q.Get("withoutChromaClipId"))
		} else {
			data, err = a.Renderer.Frame(r.Context(), p.OwnerID, r.PathValue("project"), doc, timeUS, width, q.Get("withoutChromaClipId"))
		}
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.WriteHeader(200)
		_, err = w.Write(data)
		return err
	}))
}
