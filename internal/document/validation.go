package document

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"slices"
	"strconv"
	"strings"
)

func normalizeEffect(effect map[string]any) error {
	kind, _ := effect["kind"].(string)
	direction, present := effect["direction"].(string)
	if kind == "page-curl" && present && !slices.Contains([]string{"left", "right"}, direction) {
		return invalid("书页翻页只支持左右方向")
	}
	if kind == "wipe-left" || kind == "wipe-right" {
		effect["kind"] = "wipe"
		if !slices.Contains([]string{"left", "right", "up", "down"}, direction) {
			effect["direction"] = "left"
			if kind == "wipe-right" {
				effect["direction"] = "right"
			}
		}
	} else if direction == "in" || direction == "out" {
		effect["direction"] = "left"
	}
	return nil
}
func normalizeTimes(value any) error {
	switch node := value.(type) {
	case map[string]any:
		for key, item := range node {
			if strings.HasSuffix(key, "Us") {
				raw, err := json.Marshal(item)
				if err != nil {
					return err
				}
				var exact jsonio.Integer64
				if exact.UnmarshalJSON(raw) != nil {
					return invalid("时间字段超出精确整数范围")
				}
				node[key] = json.Number(strconv.FormatInt(int64(exact), 10))
			} else if err := normalizeTimes(item); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range node {
			if err := normalizeTimes(child); err != nil {
				return err
			}
		}
	}
	return nil
}
func decimal(value any) float64 {
	if n, ok := value.(json.Number); ok {
		out, _ := n.Float64()
		return out
	}
	return 0
}
func validateClip(clip map[string]any) error {
	kind, _ := clip["kind"].(string)
	media := slices.Contains([]string{"video", "image"}, kind)
	if clip["chromaKey"] != nil && !media {
		return invalid("只有视频和图片 Clip 可以抠像")
	}
	if !slices.Contains([]string{"video", "audio"}, kind) && clip["playbackRate"] != nil && decimal(clip["playbackRate"]) != 1 {
		return invalid("只有视频和音频 Clip 可以变速")
	}
	if slices.Contains([]string{"video", "image", "audio"}, kind) {
		if id, ok := clip["assetId"].(string); !ok || id == "" {
			return invalid("媒体 Clip 必须引用素材")
		}
	}
	if kind == "text" {
		plain, _ := clip["text"].(string)
		if textutil.Trim(plain) == "" {
			return invalid("文字 Clip 不能为空")
		}
	}
	if kind == "color" && clip["color"] == nil {
		return invalid("纯色 Clip 必须指定颜色")
	}
	duration := number(clip["durationUs"])
	for _, keyframe := range list(clip["keyframes"]) {
		if number(object(keyframe)["timeUs"]) > duration {
			return invalid("关键帧必须位于 Clip 范围内")
		}
	}
	effects := list(clip["timedEffects"])
	if len(effects) > 0 && !media {
		return invalid("只有视频和图片 Clip 可以添加定时视觉效果")
	}
	ids := map[string]bool{}
	for _, effectValue := range effects {
		effect := object(effectValue)
		id, _ := effect["id"].(string)
		if ids[id] {
			return invalid("同一 Clip 的定时效果 ID 必须唯一")
		}
		ids[id] = true
		if decimal(effect["progressStart"]) >= decimal(effect["progressEnd"]) {
			return invalid("效果进度区间必须递增")
		}
		if number(effect["durationUs"]) > duration || number(effect["startUs"]) > duration-number(effect["durationUs"]) {
			return invalid("定时效果必须位于 Clip 范围内")
		}
	}
	return nil
}
