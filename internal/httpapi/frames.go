package httpapi

import (
	"context"
	"mime"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type FrameExtraction interface {
	Extract(context.Context, string, string, projectassets.FrameRequest) ([]byte, string, string, error)
}

// AssetFrames serves read-only frame derivation from one owned project original.
type AssetFrames struct{ Extractor FrameExtraction }

func (a AssetFrames) Install(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/files/{asset}/frames", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if a.Extractor == nil {
			return fault.New(503, "video_frame_engine_unavailable", "视频帧提取引擎尚未配置或不可用")
		}
		body, err := jsonio.Decode[projectassets.FrameRequest](w, r, 4096)
		if err != nil {
			return err
		}
		data, contentType, name, err := a.Extractor.Extract(r.Context(), actor.OwnerID, r.PathValue("asset"), body)
		if err != nil {
			return err
		}
		if err := actor.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, err = w.Write(data)
		return err
	}))
}
