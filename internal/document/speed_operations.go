package document

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
)

func decimalJSON(value float64) json.Number {
	return json.Number(strconv.FormatFloat(value, 'g', -1, 64))
}
func truncate(value string, limit int) string {
	characters := []rune(value)
	if len(characters) > limit {
		return string(characters[:limit])
	}
	return value
}
func textIndex(index int) string { return strconv.Itoa(index) }
func rateOf(clip map[string]any) float64 {
	if clip["playbackRate"] == nil {
		return 1
	}
	return decimal(clip["playbackRate"])
}
func scaledDuration(clip map[string]any, rate float64) (int64, error) {
	value := max(1, math.Floor(float64(number(clip["durationUs"]))*(rateOf(clip)/rate)))
	if math.IsNaN(value) || math.IsInf(value, 0) || value >= float64(math.MaxInt64) {
		return 0, invalid("变速时长超出范围")
	}
	return int64(value), nil
}

func setClipSpeed(value, op map[string]any) error {
	selectedTrack, selected, err := findClip(value, text(op["clipId"]))
	if err != nil {
		return err
	}
	group := text(selected["linkGroupId"])
	oldEnd := number(selected["timelineStartUs"]) + number(selected["durationUs"])
	rate := decimal(op["playbackRate"])
	duration, err := scaledDuration(selected, rate)
	if err != nil {
		return err
	}
	delta := duration - number(selected["durationUs"])
	speedIDs, followingIDs, followingGroups := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range list(value["tracks"]) {
		for _, item := range list(object(t)["clips"]) {
			clip := object(item)
			if clip["id"] == selected["id"] || (group != "" && text(clip["linkGroupId"]) == group) {
				speedIDs[text(clip["id"])] = true
			}
		}
	}
	for _, item := range list(selectedTrack["clips"]) {
		clip := object(item)
		if op["ripple"] == true && number(clip["timelineStartUs"]) >= oldEnd && !speedIDs[text(clip["id"])] {
			followingIDs[text(clip["id"])] = true
			if group := text(clip["linkGroupId"]); group != "" {
				followingGroups[group] = true
			}
		}
	}
	for _, t := range list(value["tracks"]) {
		track := object(t)
		for _, item := range list(track["clips"]) {
			clip := object(item)
			if !speedIDs[text(clip["id"])] {
				if delta != 0 && (followingIDs[text(clip["id"])] || followingGroups[text(clip["linkGroupId"])]) {
					if track["locked"] == true {
						return editError("track_locked", "后续片段的轨道已锁定")
					}
					start := number(clip["timelineStartUs"])
					if delta > 0 && start > math.MaxInt64-delta {
						return invalid("后续片段时间超出范围")
					}
					start += delta
					if start < 0 {
						return editError("invalid_clip_start", "后续关联片段不能移到时间轴起点之前")
					}
					clip["timelineStartUs"] = integer(start)
				}
				continue
			}
			if track["locked"] == true {
				return editError("track_locked", "轨道已锁定")
			}
			if clip["kind"] != "audio" && clip["kind"] != "video" {
				return invalid("只有视频和音频 Clip 可以变速")
			}
			ratio := rateOf(clip) / rate
			duration, err := scaledDuration(clip, rate)
			if err != nil {
				return err
			}
			clip["timedEffects"] = scaleEffects(clip, ratio, duration)
			for _, item := range list(clip["keyframes"]) {
				key := object(item)
				key["timeUs"] = integer(roundedScale(number(key["timeUs"]), ratio, duration))
			}
			for _, key := range []string{"transitionIn", "transitionOut"} {
				if edge := object(clip[key]); edge != nil {
					edge["durationUs"] = integer(roundedScale(number(edge["durationUs"]), ratio, min(duration, 10_000_000)))
				}
			}
			clip["durationUs"], clip["playbackRate"] = integer(duration), op["playbackRate"]
		}
	}
	return nil
}

func reconcileAudioCrossfades(value map[string]any) {
	byID := positions(value)
	kept := []any{}
	for _, item := range list(value["transitions"]) {
		transition := object(item)
		if !audioSeam(text(transition["kind"])) {
			kept = append(kept, item)
			continue
		}
		left, lok := byID[text(transition["fromClipId"])]
		right, rok := byID[text(transition["toClipId"])]
		if !lok || !rok || left.track["id"] != right.track["id"] || left.track["kind"] != "audio" || left.clip["kind"] != "audio" || right.clip["kind"] != "audio" {
			continue
		}
		ordered := slices.Clone(list(left.track["clips"]))
		slices.SortStableFunc(ordered, func(a, b any) int {
			x, y := object(a), object(b)
			l, r := number(x["timelineStartUs"]), number(y["timelineStartUs"])
			if l < r {
				return -1
			}
			if l > r {
				return 1
			}
			return stringsCompare(text(x["id"]), text(y["id"]))
		})
		adjacent := false
		for index, c := range ordered {
			if object(c)["id"] == left.clip["id"] && index+1 < len(ordered) && object(ordered[index+1])["id"] == right.clip["id"] {
				adjacent = true
			}
		}
		start := number(right.clip["timelineStartUs"])
		stop := min(number(left.clip["timelineStartUs"])+number(left.clip["durationUs"]), start+number(right.clip["durationUs"]))
		if !adjacent || stop <= start || number(left.clip["timelineStartUs"]) >= start {
			continue
		}
		transition["durationUs"] = integer(stop - start)
		kept = append(kept, item)
	}
	value["transitions"] = kept
}
func stringsCompare(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
