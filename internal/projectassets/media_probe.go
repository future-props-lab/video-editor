package projectassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

func (e *MediaEngine) localOutput(ctx context.Context, directory, executable string, args []string, input []byte, limit int64) (body []byte, err error) {
	session, err := process.StartDuplex(ctx, process.DuplexOptions{Executable: executable, Args: args, Dir: directory, Env: []string{"PATH=" + e.config.ToolDirectory + ":/usr/bin:/bin", "LANG=en_US.UTF-8", "FPL_VIDEO_TOOL_DIRECTORY=" + e.config.ToolDirectory, "FPL_VIDEO_MEDIA_COMMAND_TIMEOUT=300"}, GracePeriod: 250 * time.Millisecond})
	if err != nil {
		return nil, err
	}
	defer func() {
		if cleanup := session.Close(); cleanup != nil {
			err = errors.Join(err, cleanup)
		}
	}()
	if len(input) > 0 {
		if _, err = session.Stdin().Write(input); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
	}
	if err = session.Stdin().Close(); err != nil {
		return nil, err
	}
	body, err = io.ReadAll(io.LimitReader(session.Stdout(), limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, mediaInvalid("素材处理回执超过容量")
	}
	if _, err = session.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return body, nil
}
func (e *MediaEngine) probe(ctx context.Context, directory, name string, formatHint ...string) (json.RawMessage, error) {
	args := []string{"-v", "error", "-protocol_whitelist", "file,pipe"}
	if len(formatHint) > 0 && formatHint[0] != "" {
		args = append(args, "-f", formatHint[0])
	}
	args = append(args, "-show_entries", "format=duration,format_name:stream=index,codec_type,codec_name,width,height,avg_frame_rate,pix_fmt,nb_frames,sample_rate,channels", "-of", "json", name)
	raw, err := e.localOutput(ctx, directory, filepath.Join(e.config.ToolDirectory, "ffprobe"), args, nil, 1<<20)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil || value == nil {
		return nil, mediaInvalid("素材探测回执无效")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return nil, mediaInvalid("素材探测回执有多余内容")
	}
	duration := float64(0)
	if format, ok := value["format"].(map[string]any); ok {
		if text, ok := format["duration"].(string); ok && text != "" {
			duration, err = strconv.ParseFloat(text, 64)
			if err != nil || math.IsInf(duration, 0) || math.IsNaN(duration) || duration > float64(math.MaxInt64)/1e6 {
				return nil, mediaInvalid("素材时长不符合处理边界")
			}
		}
	}
	value["durationUs"] = int64(max(0, math.RoundToEven(duration*1e6)))
	return json.Marshal(value)
}
func mediaExpectedFiles(kind, asset string, probe json.RawMessage) map[string]string {
	result := map[string]string{}
	switch kind {
	case "image":
		result["thumbnail"] = asset + "-thumbnail.png"
	case "audio":
		result["proxy"] = asset + "-proxy.m4a"
		result["waveform"] = asset + "-waveform.png"
	case "video":
		suffix := "mp4"
		var facts struct {
			Streams []struct {
				Kind  string `json:"codec_type"`
				Pixel string `json:"pix_fmt"`
			}
		}
		_ = json.Unmarshal(probe, &facts)
		for _, stream := range facts.Streams {
			if stream.Kind == "video" {
				for _, prefix := range []string{"yuva", "rgba", "bgra", "argb", "abgr"} {
					if strings.HasPrefix(stream.Pixel, prefix) {
						suffix = "webm"
					}
				}
				break
			}
		}
		result["proxy"] = asset + "-proxy." + suffix
		result["thumbnail"] = asset + "-thumbnail.png"
	}
	return result
}

func mediaInputFormat(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".wav":
		return "wav"
	case ".mp4", ".mov", ".m4a":
		return "mov"
	case ".mkv", ".webm":
		return "matroska"
	case ".mp3":
		return "mp3"
	case ".aac":
		return "aac"
	case ".flac":
		return "flac"
	case ".ogg":
		return "ogg"
	case ".png":
		return "png_pipe"
	case ".jpg", ".jpeg":
		return "jpeg_pipe"
	case ".webp":
		return "webp_pipe"
	}
	return ""
}
