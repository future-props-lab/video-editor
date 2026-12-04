package document

import (
	"math"
	"slices"
)

func audioPair(value, op map[string]any, align bool) (map[string]any, map[string]any, map[string]any, error) {
	byID := positions(value)
	from, to := text(op["fromClipId"]), text(op["toClipId"])
	left, lok := byID[from]
	right, rok := byID[to]
	if !lok || !rok {
		return nil, nil, nil, editError("clip_not_found", "找不到音频片段")
	}
	track, source, target := left.track, left.clip, right.clip
	ordered := slices.Clone(list(track["clips"]))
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
	for i := 0; i+1 < len(ordered); i++ {
		if text(object(ordered[i])["id"]) == from && text(object(ordered[i+1])["id"]) == to {
			adjacent = true
		}
	}
	if right.track["id"] != track["id"] || track["kind"] != "audio" || source["kind"] != "audio" || target["kind"] != "audio" || !adjacent || (!align && number(source["timelineStartUs"]) >= number(target["timelineStartUs"])) {
		return nil, nil, nil, editError("invalid_audio_seam", "请选择同一音频轨上按时间相邻的两个片段")
	}
	if align && source["assetId"] != target["assetId"] {
		return nil, nil, nil, editError("different_audio_assets", "首版仅支持同一素材的音频接缝")
	}
	if align && (source["sourceLoop"] == true || target["sourceLoop"] == true) {
		return nil, nil, nil, editError("looped_audio_seam", "循环播放片段暂不支持相似接点")
	}
	if text(source["linkGroupId"]) != "" || text(target["linkGroupId"]) != "" {
		return nil, nil, nil, editError("linked_audio_seam", "请先分离与画面关联的音频片段")
	}
	if track["locked"] == true {
		return nil, nil, nil, editError("track_locked", "音频轨已锁定")
	}
	if !align && number(source["timelineStartUs"])+number(source["durationUs"]) < number(target["timelineStartUs"]) {
		return nil, nil, nil, editError("audio_seam_gap", "请先对齐两个音频片段")
	}
	return track, source, target, nil
}

func shiftAudioFollowers(value, track, target map[string]any, delta int64, skipZero bool) error {
	if skipZero && delta == 0 {
		return nil
	}
	following, groups := map[string]bool{}, map[string]bool{}
	for _, item := range list(track["clips"]) {
		clip := object(item)
		if clip["id"] != target["id"] && number(clip["timelineStartUs"]) > number(target["timelineStartUs"]) {
			following[text(clip["id"])] = true
			if group := text(clip["linkGroupId"]); group != "" {
				groups[group] = true
			}
		}
	}
	for _, t := range list(value["tracks"]) {
		other := object(t)
		for _, item := range list(other["clips"]) {
			clip := object(item)
			if !following[text(clip["id"])] && !groups[text(clip["linkGroupId"])] {
				continue
			}
			if other["locked"] == true {
				return editError("track_locked", "后续片段的轨道已锁定")
			}
			start := number(clip["timelineStartUs"])
			if delta > 0 && start > math.MaxInt64-delta {
				return invalid("后续片段时间超出范围")
			}
			start += delta
			if start < 0 {
				return editError("invalid_clip_start", "后续片段不能移到时间轴起点之前")
			}
			clip["timelineStartUs"] = integer(start)
		}
	}
	return nil
}

func applyAudioOperation(value, op map[string]any) error {
	align := op["type"] == "alignAudioSeam"
	track, source, target, err := audioPair(value, op, align)
	if err != nil {
		return err
	}
	duration := number(op["durationUs"])
	if align {
		duration = number(op["fadeDurationUs"])
	}
	if duration >= min(number(source["durationUs"]), number(target["durationUs"])) {
		if align {
			return editError("audio_seam_too_short", "候选点后可用音频不足以完成淡化")
		}
		return editError("transition_too_long", "转场时长必须短于两段音频")
	}
	newStart := number(source["timelineStartUs"]) + number(source["durationUs"]) - duration
	if newStart <= number(source["timelineStartUs"]) {
		return editError("invalid_transition_order", "转场起点无效")
	}
	if err := shiftAudioFollowers(value, track, target, newStart-number(target["timelineStartUs"]), !align); err != nil {
		return err
	}
	target["timelineStartUs"] = integer(newStart)
	if align {
		target["sourceInUs"] = op["sourceInUs"]
	}
	for _, item := range list(value["transitions"]) {
		existing := object(item)
		if existing["fromClipId"] != source["id"] || existing["toClipId"] != target["id"] {
			continue
		}
		if align {
			if !audioSeam(text(existing["kind"])) {
				return editError("invalid_transition_kind", "接缝已有其他转场")
			}
			existing["durationUs"] = integer(duration)
		} else {
			if existing["id"] != op["transitionId"] || !audioSeam(text(existing["kind"])) {
				return editError("transition_exists", "接缝已有其他转场")
			}
			existing["kind"], existing["durationUs"], existing["easing"] = op["kind"], integer(duration), op["easing"]
		}
		return nil
	}
	for _, item := range list(value["transitions"]) {
		if object(item)["id"] == op["transitionId"] {
			return editError("transition_exists", "转场 ID 已存在")
		}
	}
	kind, easing := "audio-crossfade", "linear"
	if !align {
		kind, easing = text(op["kind"]), text(op["easing"])
		if !audioSeam(kind) {
			return editError("invalid_transition_kind", "不支持的音频转场")
		}
	}
	value["transitions"] = append(list(value["transitions"]), map[string]any{"id": op["transitionId"], "kind": kind, "durationUs": integer(duration), "placement": "between", "fromClipId": source["id"], "toClipId": target["id"], "direction": "left", "easing": easing})
	return nil
}

// Alignment changes source time, so the use case additionally checks that these
// originals are ready audio assets after validating the resulting source range.
func (b Batch) AlignmentAssets(d Document) []string {
	ids := map[string]bool{}
	for _, op := range b.Operations {
		if op["type"] != "alignAudioSeam" {
			continue
		}
		_, clip, err := findClip(d.Value, text(op["toClipId"]))
		if err == nil {
			ids[text(clip["assetId"])] = true
		}
	}
	delete(ids, "")
	out := []string{}
	for id := range ids {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
