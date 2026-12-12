package document

import (
	"bytes"
	"encoding/json"
	"slices"
)

func nonnull(value any) any {
	switch v := value.(type) {
	case map[string]any:
		o := map[string]any{}
		for k, x := range v {
			if x != nil {
				o[k] = nonnull(x)
			}
		}
		return o
	case []any:
		o := []any{}
		for _, x := range v {
			o = append(o, nonnull(x))
		}
		return o
	}
	return value
}
func same(a, b any) bool {
	left, _ := json.Marshal(nonnull(a))
	right, _ := json.Marshal(nonnull(b))
	return bytes.Equal(left, right)
}
func sortObjects(items []any, key string) {
	slices.SortStableFunc(items, func(a, b any) int { return stringsCompare(text(object(a)[key]), text(object(b)[key])) })
}

// MergeSelection freezes the original selection, neighboring transitions and
// settings; unrelated edits remain compatible with applying the result.
func (d Document) MergeSelection(ids []string) (map[string]any, error) {
	value := object(nonnull(d.Value))
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	entries := []clipPosition{}
	for _, t := range list(value["tracks"]) {
		track := object(t)
		for _, c := range list(track["clips"]) {
			clip := object(c)
			if selected[text(clip["id"])] {
				entries = append(entries, clipPosition{track, clip})
			}
		}
	}
	if len(selected) < 2 || len(selected) > 100 || len(entries) != len(selected) {
		return nil, editError("invalid_merge_selection", "请选择 2～100 个有效视频片段")
	}
	track := entries[0].track
	clips := []any{}
	for _, e := range entries {
		if e.track["id"] != track["id"] {
			return nil, editError("merge_cross_track", "只能合并同一轨道的片段")
		}
		clips = append(clips, e.clip)
	}
	if track["kind"] != "visual" && track["kind"] != "mixed" {
		return nil, editError("merge_video_required", "只能合并视频片段")
	}
	for _, c := range clips {
		if object(c)["kind"] != "video" {
			return nil, editError("merge_video_required", "只能合并视频片段")
		}
	}
	if track["locked"] == true {
		return nil, editError("track_locked", "轨道已锁定")
	}
	for _, c := range clips {
		if text(object(c)["linkGroupId"]) != "" {
			return nil, editError("merge_linked_clips", "请先解除片段的音画关联")
		}
	}
	slices.SortStableFunc(clips, func(a, b any) int {
		l, r := number(object(a)["timelineStartUs"]), number(object(b)["timelineStartUs"])
		if l < r {
			return -1
		}
		if l > r {
			return 1
		}
		return 0
	})
	for i := 0; i+1 < len(clips); i++ {
		a, b := object(clips[i]), object(clips[i+1])
		if number(a["timelineStartUs"])+number(a["durationUs"]) != number(b["timelineStartUs"]) {
			return nil, editError("merge_not_contiguous", "请选择首尾连续、无间隙或重叠的视频片段")
		}
	}
	start := number(object(clips[0])["timelineStartUs"])
	last := object(clips[len(clips)-1])
	end := number(last["timelineStartUs"]) + number(last["durationUs"])
	for _, c := range list(track["clips"]) {
		clip := object(c)
		if !selected[text(clip["id"])] && number(clip["timelineStartUs"]) < end && number(clip["timelineStartUs"])+number(clip["durationUs"]) > start {
			return nil, editError("merge_incomplete_selection", "所选范围包含未选中的片段")
		}
	}
	transitions := []any{}
	neighbors := map[string]bool{}
	for _, t := range list(value["transitions"]) {
		edge := object(t)
		a, b := text(edge["fromClipId"]), text(edge["toClipId"])
		if selected[a] || selected[b] {
			transitions = append(transitions, edge)
			if !selected[a] {
				neighbors[a] = true
			}
			if !selected[b] {
				neighbors[b] = true
			}
		}
	}
	sortObjects(transitions, "id")
	adjacent := []any{}
	for _, t := range list(value["tracks"]) {
		for _, c := range list(object(t)["clips"]) {
			if neighbors[text(object(c)["id"])] {
				adjacent = append(adjacent, c)
			}
		}
	}
	sortObjects(adjacent, "id")
	copy, _ := cloneObject(track)
	delete(copy, "clips")
	return map[string]any{"settings": value["settings"], "track": copy, "clips": clips, "transitions": transitions, "neighbors": adjacent, "startUs": integer(start), "durationUs": integer(end - start)}, nil
}
func (d Document) MergeSnapshot(source map[string]any) (Document, error) {
	value, _ := cloneObject(d.Value)
	track, _ := cloneObject(object(source["track"]))
	track["clips"], track["hidden"], track["muted"], track["locked"] = source["clips"], false, false, false
	value["tracks"] = []any{track}
	ids := map[string]bool{}
	for _, c := range list(source["clips"]) {
		ids[text(object(c)["id"])] = true
	}
	edges := []any{}
	for _, t := range list(source["transitions"]) {
		edge := object(t)
		if ids[text(edge["fromClipId"])] && ids[text(edge["toClipId"])] {
			edges = append(edges, edge)
		}
	}
	value["transitions"] = edges
	raw, _ := json.Marshal(value)
	return Normalize(raw)
}
func applyMerge(value, op, context map[string]any) error {
	if context == nil {
		return editError("merge_not_ready", "合并任务尚未校验")
	}
	source := object(context["source"])
	if source == nil {
		return editError("merge_not_ready", "合并来源未确认")
	}
	id := text(op["newClipId"])
	trackID := text(object(source["track"])["id"])
	raw, _ := json.Marshal(map[string]any{"tracks": []any{map[string]any{"id": trackID, "kind": "visual", "name": "画面", "order": 0, "clips": []any{map[string]any{"id": id, "trackId": trackID, "kind": "video", "name": context["name"], "timelineStartUs": source["startUs"], "durationUs": source["durationUs"], "assetId": context["assetId"], "fitMode": "native"}}}}})
	normalized, err := Normalize(raw)
	if err != nil {
		return err
	}
	replacement := object(list(object(normalized.Tracks()[0])["clips"])[0])
	replacement = object(nonnull(replacement))
	ids := map[string]bool{}
	names := []string{}
	for _, c := range list(source["clips"]) {
		name := text(object(c)["id"])
		ids[name] = true
		names = append(names, name)
	}
	track, _ := findTrack(value, trackID)
	external := []any{}
	for _, t := range list(source["transitions"]) {
		edge := object(t)
		a, b := text(edge["fromClipId"]), text(edge["toClipId"])
		if ids[a] && ids[b] {
			continue
		}
		copy, _ := cloneObject(edge)
		if ids[a] {
			copy["fromClipId"] = id
		}
		if ids[b] {
			copy["toClipId"] = id
		}
		external = append(external, copy)
	}
	undo := op["type"] == "undoClipMerge"
	if !undo {
		actual, err := (Document{value}).MergeSelection(names)
		if err != nil {
			return err
		}
		if !same(actual, source) {
			return editError("merge_source_changed", "片段或相关设置已变更；合并素材已保留，请重新合并")
		}
		if _, _, err = findClip(value, id); err == nil {
			return editError("duplicate_clip_id", "新片段 ID 已存在")
		}
		clips := []any{}
		for _, c := range list(track["clips"]) {
			if !ids[text(object(c)["id"])] {
				clips = append(clips, c)
			}
		}
		track["clips"] = append(clips, replacement)
		touched := map[string]bool{}
		for _, t := range list(source["transitions"]) {
			touched[text(object(t)["id"])] = true
		}
		edges := []any{}
		for _, t := range list(value["transitions"]) {
			if !touched[text(object(t)["id"])] {
				edges = append(edges, t)
			}
		}
		value["transitions"] = append(edges, external...)
	} else {
		_, current, _ := findClip(value, id)
		edges := []any{}
		for _, t := range list(value["transitions"]) {
			edge := object(t)
			if edge["fromClipId"] == id || edge["toClipId"] == id {
				edges = append(edges, edge)
			}
		}
		sortObjects(edges, "id")
		if track == nil || track["locked"] == true || !same(current, replacement) || !same(edges, external) {
			return editError("merge_result_changed", "合并片段已变更，无法恢复原片段")
		}
		for _, name := range names {
			if _, _, err := findClip(value, name); err == nil {
				return editError("duplicate_clip_id", "原片段 ID 已存在")
			}
		}
		return restoreMergeSource(value, track, source, id)
	}
	return nil
}

// Restored objects become editable. Never hand the following operations
// aliases into the task receipt used for a later merge or a retry.
func restoreMergeSource(value, track, source map[string]any, id string) error {
	restored, err := cloneObject(map[string]any{"clips": source["clips"], "transitions": source["transitions"]})
	if err != nil {
		return err
	}
	clips := []any{}
	for _, c := range list(track["clips"]) {
		if object(c)["id"] != id {
			clips = append(clips, c)
		}
	}
	track["clips"] = append(clips, list(restored["clips"])...)
	kept := withoutClipTransitions(list(value["transitions"]), id)
	value["transitions"] = append(kept, list(restored["transitions"])...)
	return nil
}
