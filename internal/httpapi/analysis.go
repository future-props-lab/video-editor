package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/compositor"
	"github.com/future-props-lab/video-editor/internal/document"
	"net/http"
	"strconv"
	"unicode/utf8"
)

type AnalysisMedia interface {
	TimelineFacts(context.Context, string, string, []string) (map[string]document.AssetFact, error)
}
type AnalysisRenderer interface {
	Text(context.Context, string, string, document.Document, string) ([]byte, error)
	Audio(context.Context, string, string, document.AudioWindow) (compositor.AudioResult, error)
}
type Analysis struct {
	Records  EditorReadModel
	Media    AnalysisMedia
	Renderer AnalysisRenderer
}

func (a Analysis) Install(mux *http.ServeMux) {
	const base = "/v1/video-editor/projects/{project}"
	mux.HandleFunc("GET "+base+"/text-clips/{clip}/layer", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		revision, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if err != nil || revision < 0 {
			return fault.New(422, "validation_error", "需要时间轴版本")
		}
		snapshot, err := a.Records.TimelineSnapshot(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if snapshot.Revision != revision {
			return fault.Revision(revision, snapshot.Revision, snapshot)
		}
		doc, err := document.Normalize(snapshot.Document)
		if err != nil {
			return err
		}
		_, ids, err := doc.TextClip(r.PathValue("clip"))
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			facts, err := a.Media.TimelineFacts(r.Context(), actor.OwnerID, r.PathValue("project"), ids)
			if err != nil {
				return err
			}
			if facts[ids[0]].Kind != "font" {
				return fault.New(404, "not_found", "字体素材不存在")
			}
		}
		if a.Renderer == nil {
			return fault.New(503, "video_frame_engine_unavailable", "文字合成引擎不可用")
		}
		data, err := a.Renderer.Text(r.Context(), actor.OwnerID, r.PathValue("project"), doc, r.PathValue("clip"))
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, no-cache")
		_, err = w.Write(data)
		return err
	}))
	mux.HandleFunc("POST "+base+"/audio-seams/candidates", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		in, err := jsonio.Decode[struct {
			Expected jsonio.Integer64 `json:"expectedRevision"`
			From     string           `json:"fromClipId"`
			To       string           `json:"toClipId"`
		}](w, r, 8192)
		if err != nil {
			return err
		}
		if in.Expected < 0 || utf8.RuneCountInString(in.From) < 1 || utf8.RuneCountInString(in.From) > 64 || utf8.RuneCountInString(in.To) < 1 || utf8.RuneCountInString(in.To) > 64 {
			return fault.New(422, "validation_error", "音频接点输入无效")
		}
		snapshot, err := a.Records.TimelineSnapshot(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if snapshot.Revision != int64(in.Expected) {
			return fault.Revision(int64(in.Expected), snapshot.Revision, snapshot)
		}
		doc, err := document.Normalize(snapshot.Document)
		if err != nil {
			return err
		}
		id, err := doc.AudioPairAsset(in.From, in.To)
		if err != nil {
			return err
		}
		facts, err := a.Media.TimelineFacts(r.Context(), actor.OwnerID, r.PathValue("project"), []string{id})
		if err != nil {
			return err
		}
		f, ok := facts[id]
		if !ok {
			return fault.New(404, "not_found", "素材不存在")
		}
		if f.Kind != "audio" || f.Processing != "ready" {
			return fault.New(422, "audio_not_ready", "音频素材尚未准备好")
		}
		window, err := doc.AudioWindow(in.From, in.To, f.DurationUS)
		if err != nil {
			return err
		}
		if a.Renderer == nil {
			return fault.New(503, "video_audio_analysis_unavailable", "音频候选分析暂不可用")
		}
		result, err := a.Renderer.Audio(r.Context(), actor.OwnerID, r.PathValue("project"), window)
		if err != nil {
			return err
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		current, err := a.Records.TimelineSnapshot(r.Context(), actor.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if current.Revision != snapshot.Revision {
			return fault.Revision(snapshot.Revision, current.Revision, current)
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
