package exporting

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

func verifyProbe(raw json.RawMessage, preset Preset, duration int64) error {
	return verifyVariantProbe(raw, preset, duration, false)
}
func verifyVariantProbe(raw json.RawMessage, preset Preset, duration int64, transparent bool) error {
	var probe struct {
		Duration int64 `json:"durationUs"`
		Streams  []struct {
			Kind          string `json:"codec_type"`
			Codec         string `json:"codec_name"`
			Width, Height int
			Pixel         string `json:"pix_fmt"`
			FPS           string `json:"avg_frame_rate"`
			Frames        string `json:"nb_frames"`
			SampleRate    string `json:"sample_rate"`
		} `json:"streams"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return engineUnavailable()
	}
	video, audio := false, false
	frames := int64(math.RoundToEven(float64(duration) / 1_000_000 * float64(preset.FPS)))
	codec, pixel := "h264", "yuv420p"
	if transparent {
		frames = (duration*int64(preset.FPS) + 999999) / 1000000
		codec, pixel = "prores", "yuva444p12le"
	}
	for _, stream := range probe.Streams {
		switch stream.Kind {
		case "video":
			if video || stream.Codec != codec || stream.Width != preset.Width || stream.Height != preset.Height || stream.Pixel != pixel {
				return engineUnavailable()
			}
			count, err := strconv.ParseInt(stream.Frames, 10, 64)
			if err != nil || count != frames {
				return engineUnavailable()
			}
			parts := strings.Split(stream.FPS, "/")
			if len(parts) != 2 {
				return engineUnavailable()
			}
			a, _ := strconv.ParseFloat(parts[0], 64)
			b, _ := strconv.ParseFloat(parts[1], 64)
			if b == 0 || math.Abs(a/b-float64(preset.FPS)) > 0.001 {
				return engineUnavailable()
			}
			video = true
		case "audio":
			if audio || stream.Codec != "aac" || stream.SampleRate != "48000" {
				return engineUnavailable()
			}
			audio = true
		}
	}
	tolerance := int64(math.RoundToEven(1_000_000 / float64(preset.FPS)))
	delta := probe.Duration - duration
	if delta < 0 {
		delta = -delta
	}
	if !video || !audio || delta > max(tolerance, 2000) {
		return engineUnavailable()
	}
	return nil
}
