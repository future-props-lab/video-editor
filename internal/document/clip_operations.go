package document

import (
	"math"
	"slices"
)

func cropEffects(clip map[string]any, offset, duration int64) []any {
	out := []any{}
	for _, item := range list(clip["timedEffects"]) {
		effect := object(item)
		originalStart, originalDuration := number(effect["startUs"]), number(effect["durationUs"])
		start, stop := max(originalStart, offset), min(originalStart+originalDuration, offset+duration)
		if stop <= start {
			continue
		}
		clone, _ := cloneObject(effect)
		phase := decimal(effect["progressStart"])
		through := 1.0
		if effect["progressEnd"] != nil {
			through = decimal(effect["progressEnd"])
		}
		delta := through - phase
		clone["startUs"], clone["durationUs"] = integer(start-offset), integer(stop-start)
		clone["progressStart"] = decimalJSON(phase + delta*float64(start-originalStart)/float64(originalDuration))
		clone["progressEnd"] = decimalJSON(phase + delta*float64(stop-originalStart)/float64(originalDuration))
		out = append(out, clone)
	}
	return out
}
func roundedScale(value int64, ratio float64, limit int64) int64 {
	v := math.RoundToEven(float64(value) * ratio)
	if v >= float64(limit) {
		return limit
	}
	return int64(v)
}
func scaleEffects(clip map[string]any, ratio float64, duration int64) []any {
	out := []any{}
	for _, item := range list(clip["timedEffects"]) {
		effect := object(item)
		startFloat := math.Floor(float64(number(effect["startUs"])) * ratio)
		if startFloat >= float64(duration) {
			continue
		}
		start := int64(startFloat)
		stopFloat := math.Floor(float64(number(effect["startUs"])+number(effect["durationUs"])) * ratio)
		stop := duration
		if stopFloat < float64(duration) {
			stop = int64(stopFloat)
		}
		if stop > start {
			clone, _ := cloneObject(effect)
			clone["startUs"], clone["durationUs"] = integer(start), integer(stop-start)
			out = append(out, clone)
		}
	}
	return out
}
func applyClipOperation(value, op map[string]any) error {
	kind, id := text(op["type"]), text(op["clipId"])
	switch kind {
	case "addClip":
		return placeClip(value, nil, object(op["clip"]))
	case "updateClip":
		_, clip, err := findClip(value, id)
		if err != nil {
			return err
		}
		copyAllowed(clip, object(op["patch"]), []string{"name", "text", "color", "fontAssetId", "fontSize", "textColor", "textMaxWidth", "textStyle", "volume", "muted", "fitMode", "heightPercent", "transform", "chromaKey", "timedEffects"})
		return nil
	case "moveClip":
		old, clip, err := removeClip(value, id)
		if err != nil {
			return err
		}
		clip["trackId"], clip["timelineStartUs"] = op["trackId"], op["timelineStartUs"]
		return placeClip(value, old, clip)
	case "removeClip", "rippleDelete":
		return deleteClip(value, id, kind == "rippleDelete")
	case "duplicateClip":
		return duplicateClip(value, id, text(op["newClipId"]))
	case "trimClip":
		_, clip, err := findClip(value, id)
		if err != nil {
			return err
		}
		offset := number(op["timelineStartUs"]) - number(clip["timelineStartUs"])
		duration := number(op["durationUs"])
		clip["timedEffects"] = cropEffects(clip, offset, duration)
		keys := []any{}
		for _, item := range list(clip["keyframes"]) {
			key := object(item)
			time := number(key["timeUs"]) - offset
			if time >= 0 && time <= duration {
				key["timeUs"] = integer(time)
				keys = append(keys, key)
			}
		}
		clip["keyframes"] = keys
		for _, field := range []string{"transitionIn", "transitionOut"} {
			if edge := object(clip[field]); edge != nil {
				edge["durationUs"] = integer(min(number(edge["durationUs"]), duration))
			}
		}
		copyAllowed(clip, op, []string{"timelineStartUs", "durationUs", "sourceInUs"})
		return nil
	case "setClipSpeed":
		return setClipSpeed(value, op)
	case "splitClip":
		return splitClip(value, op)
	case "restoreClipStates":
		for _, item := range list(op["clips"]) {
			restored := object(item)
			track, current, err := findClip(value, text(restored["id"]))
			if err != nil {
				return err
			}
			if restored["trackId"] != track["id"] {
				return editError("invalid_track_kind", "恢复片段不能改变所属轨道")
			}
			clear(current)
			for k, v := range restored {
				current[k] = v
			}
		}
		return nil
	case "separateClip":
		return separateClip(value, op)
	case "addKeyframe", "updateKeyframe", "removeKeyframe":
		_, clip, err := findClip(value, id)
		if err != nil {
			return err
		}
		keys := list(clip["keyframes"])
		key := object(op["keyframe"])
		if kind == "addKeyframe" {
			clip["keyframes"] = append(keys, key)
			return nil
		}
		keyID := text(op["keyframeId"])
		if keyID == "" {
			keyID = text(key["id"])
		}
		for index, item := range keys {
			current := object(item)
			if text(current["id"]) == keyID {
				if kind == "updateKeyframe" {
					for k, v := range key {
						current[k] = v
					}
				} else {
					clip["keyframes"] = slices.Delete(keys, index, index+1)
				}
				return nil
			}
		}
		return editError("keyframe_not_found", "找不到关键帧")
	case "setTransition":
		_, clip, err := findClip(value, id)
		if err != nil {
			return err
		}
		key := "transitionIn"
		if op["edge"] == "out" {
			key = "transitionOut"
		}
		if transition, ok := op["transition"]; ok {
			clip[key] = transition
		} else {
			delete(clip, key)
		}
		return nil
	case "addTransition":
		transition := object(op["transition"])
		if transition["placement"] != "between" {
			return editError("invalid_transition_placement", "独立转场只能用于接缝")
		}
		items := list(value["transitions"])
		for _, item := range items {
			if object(item)["id"] == transition["id"] {
				return editError("transition_exists", "转场 ID 已存在")
			}
		}
		transition["placement"] = "between"
		value["transitions"] = append(items, transition)
		return nil
	case "updateTransition", "removeTransition":
		items := list(value["transitions"])
		for index, item := range items {
			transition := object(item)
			if transition["id"] == op["transitionId"] {
				if kind == "updateTransition" {
					copyAllowed(transition, object(op["patch"]), []string{"kind", "durationUs", "direction", "easing"})
					transition["placement"] = "between"
				} else {
					value["transitions"] = slices.Delete(items, index, index+1)
				}
				return nil
			}
		}
		return editError("transition_not_found", "找不到指定转场")
	case "alignAudioSeam", "setAudioTransition":
		return applyAudioOperation(value, op)
	}
	return invalid("未知时间线操作")
}

func splitClip(value, op map[string]any) error {
	selectedTrack, selected, err := findClip(value, text(op["clipId"]))
	if err != nil {
		return err
	}
	group := text(selected["linkGroupId"])
	candidates := []clipPosition{{selectedTrack, selected}}
	at := number(op["atUs"])
	if group != "" {
		candidates = []clipPosition{}
		for _, t := range list(value["tracks"]) {
			track := object(t)
			for _, item := range list(track["clips"]) {
				clip := object(item)
				if text(clip["linkGroupId"]) == group && number(clip["timelineStartUs"]) < at && at < number(clip["timelineStartUs"])+number(clip["durationUs"]) {
					candidates = append(candidates, clipPosition{track, clip})
				}
			}
		}
	}
	newIDs := object(op["linkedNewClipIds"])
	newGroup := text(op["newLinkGroupId"])
	if newGroup == "" {
		newGroup = "right-" + text(op["newClipId"])
	}
	newGroup = truncate(newGroup, 64)
	for index, pair := range candidates {
		clip, track := pair.clip, pair.track
		offset := at - number(clip["timelineStartUs"])
		duration := number(clip["durationUs"])
		if offset <= 0 || offset >= duration {
			return editError("invalid_split", "分割点必须位于 Clip 内部")
		}
		newID := text(op["newClipId"])
		if clip["id"] != op["clipId"] {
			newID = text(newIDs[text(clip["id"])])
			if newID == "" {
				newID = truncate(text(op["newClipId"]), 48) + "-" + textIndex(index)
			}
		}
		right, err := cloneObject(clip)
		if err != nil {
			return err
		}
		right["timedEffects"] = cropEffects(clip, offset, duration-offset)
		clip["timedEffects"] = cropEffects(clip, 0, offset)
		rate := 1.0
		if clip["playbackRate"] != nil {
			rate = decimal(clip["playbackRate"])
		}
		sourceOffset := math.Floor(float64(offset) * rate)
		if sourceOffset >= float64(math.MaxInt64) || number(clip["sourceInUs"]) > math.MaxInt64-int64(sourceOffset) {
			return invalid("源时间区间超出范围")
		}
		right["id"], right["timelineStartUs"], right["durationUs"], right["sourceInUs"] = newID, integer(at), integer(duration-offset), integer(number(clip["sourceInUs"])+int64(sourceOffset))
		if group != "" {
			right["linkGroupId"] = newGroup
		}
		delete(right, "transitionIn")
		delete(clip, "transitionOut")
		clip["durationUs"] = integer(offset)
		track["clips"] = append(list(track["clips"]), right)
		for _, item := range list(value["transitions"]) {
			transition := object(item)
			if transition["fromClipId"] == clip["id"] && transition["placement"] == "between" {
				transition["fromClipId"] = newID
			}
		}
	}
	return nil
}

func separateClip(value, op map[string]any) error {
	mixed, clip, err := findClip(value, text(op["clipId"]))
	if err != nil {
		return err
	}
	if mixed["kind"] != "mixed" || clip["kind"] != "video" {
		return editError("invalid_separation", "只有混合轨中的视频 Clip 可以分离")
	}
	visual, err := findTrack(value, text(op["visualTrackId"]))
	if err != nil {
		return err
	}
	audio, err := findTrack(value, text(op["audioTrackId"]))
	if err != nil {
		return err
	}
	if visual["kind"] != "visual" || audio["kind"] != "audio" {
		return editError("invalid_track_kind", "分离目标轨道类型不正确")
	}
	if visual["locked"] == true || audio["locked"] == true {
		return editError("track_locked", "分离目标轨道已锁定")
	}
	start, end := number(clip["timelineStartUs"]), number(clip["timelineStartUs"])+number(clip["durationUs"])
	for _, item := range list(visual["clips"]) {
		other := object(item)
		if start < number(other["timelineStartUs"])+number(other["durationUs"]) && end > number(other["timelineStartUs"]) {
			return editError("clip_overlap", "分离后视觉 Clip 与其他片段重叠")
		}
	}
	if _, _, err := removeClip(value, text(clip["id"])); err != nil {
		return err
	}
	picture, _ := cloneObject(clip)
	sound, _ := cloneObject(clip)
	picture["trackId"] = visual["id"]
	sound["id"], sound["trackId"], sound["kind"] = op["audioClipId"], audio["id"], "audio"
	delete(sound, "linkGroupId")
	delete(sound, "timedEffects")
	for _, key := range []string{"transitionIn", "transitionOut"} {
		if transition := object(sound[key]); transition != nil && transition["kind"] != "audio-crossfade" {
			delete(sound, key)
		}
	}
	visual["clips"] = append(list(visual["clips"]), picture)
	audio["clips"] = append(list(audio["clips"]), sound)
	return nil
}
