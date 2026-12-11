package document

import (
	"bytes"
	"encoding/hex"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
)

// EmptyFrame is the exact no-clip compositor case: an opaque project color,
// cropped to the default capture frame and resized to width by floor(width*9/16).
// A populated timeline requires the specialized compositor, never a blank fallback.
func (d Document) EmptyFrame(timeUS int64, width int, compare string) ([]byte, error) {
	if width < 320 || width > 1920 || timeUS < 0 {
		return nil, invalid("预览尺寸或时间无效")
	}
	duration, err := d.Duration()
	if err != nil {
		return nil, err
	}
	if timeUS > duration {
		return nil, fault.New(422, "invalid_time", "预览时间超出时间轴")
	}
	if compare != "" {
		return nil, fault.New(422, "invalid_compare_clip", "对比片段不存在或未启用抠像")
	}
	if d.HasClips() {
		return nil, fault.New(503, "video_frame_engine_unavailable", "精确画面合成引擎尚未连接")
	}
	settings := object(d.Value["settings"])
	paint, _ := settings["backgroundColor"].(string)
	rgb, err := hex.DecodeString(strings.TrimPrefix(paint, "#"))
	if err != nil || len(rgb) != 3 {
		return nil, invalid("项目底色无效")
	}
	frame := image.NewNRGBA(image.Rect(0, 0, width, width*9/16))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}), image.Point{}, draw.Src)
	var output bytes.Buffer
	if err := png.Encode(&output, frame); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
