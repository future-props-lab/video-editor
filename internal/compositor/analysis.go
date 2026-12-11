package compositor

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"math"
	"time"
)

func (e *Engine) Text(ctx context.Context, owner, project string, doc document.Document, id string) ([]byte, error) {
	clip, ids, err := doc.TextClip(id)
	if err != nil {
		return nil, err
	}
	raw, err := e.run(ctx, owner, project, ids, map[string]any{"operation": "text", "clip": clip}, 45*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeImage(raw, 0, 0)
}

type AudioCandidate struct {
	SourceUS int64     `json:"sourceInUs"`
	FadeUS   int64     `json:"suggestedFadeUs"`
	Reasons  []string  `json:"matchReasons"`
	Peaks    []float64 `json:"peaks"`
}
type AudioResult struct {
	AssetID     string           `json:"assetId"`
	ReferenceUS int64            `json:"referenceStartUs"`
	Peaks       []float64        `json:"referencePeaks"`
	Candidates  []AudioCandidate `json:"candidates"`
}

func (e *Engine) Audio(ctx context.Context, owner, project string, window document.AudioWindow) (AudioResult, error) {
	var result AudioResult
	encoded, _ := json.Marshal(window)
	var body map[string]any
	_ = json.Unmarshal(encoded, &body)
	body["operation"] = "audio-seams"
	raw, err := e.run(ctx, owner, project, []string{window.AssetID}, body, 150*time.Second)
	if err != nil {
		return result, err
	}
	var reply struct {
		Schema int         `json:"schema_version"`
		Result AudioResult `json:"result"`
		Error  *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Schema != 1 {
		return result, unavailable()
	}
	if reply.Error != nil {
		switch reply.Error.Code {
		case "audio_source_missing", "audio_duration_unsupported", "audio_decode_failed":
			return result, fault.New(422, reply.Error.Code, "音频分析解码失败或时长不适用")
		}
		return result, fault.New(503, "video_audio_analysis_unavailable", "音频候选分析暂不可用")
	}
	result = reply.Result
	validPeaks := func(p []float64) bool {
		if len(p) != 64 && len(p) != 0 {
			return false
		}
		for _, v := range p {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return false
			}
		}
		return true
	}
	if result.AssetID != window.AssetID || result.ReferenceUS != max(int64(0), window.ReferenceEndUS-2_000_000) || !validPeaks(result.Peaks) || len(result.Candidates) > 3 {
		return AudioResult{}, unavailable()
	}
	for _, c := range result.Candidates {
		if c.SourceUS < 0 || c.SourceUS+2_000_000 > window.SearchEndUS || c.FadeUS <= 0 || c.FadeUS > 2_000_000 || !validPeaks(c.Peaks) {
			return AudioResult{}, unavailable()
		}
	}
	return result, nil
}
