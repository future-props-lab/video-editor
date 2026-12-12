package document

// placeClip shares destination validation for new and moved clips. A video
// moved out of a mixed track must use the explicit separation operation.
func placeClip(value, source, clip map[string]any) error {
	target, err := findTrack(value, text(clip["trackId"]))
	if err != nil {
		return err
	}
	if text(source["kind"]) == "mixed" && text(target["kind"]) != "mixed" && text(clip["kind"]) == "video" {
		return editError("invalid_track_kind", "Clip 类型与轨道不匹配")
	}
	if err := checkTrackKind(target, clip); err != nil {
		return err
	}
	target["clips"] = append(list(target["clips"]), clip)
	return nil
}

func duplicateClip(value map[string]any, id, newID string) error {
	track, clip, err := findClip(value, id)
	if err != nil {
		return err
	}
	duplicate, err := cloneObject(clip)
	if err != nil {
		return err
	}
	if newID == "" {
		newID = id + "-copy"
	}
	duplicate["id"] = newID
	duplicate["timelineStartUs"] = integer(number(clip["timelineStartUs"]) + number(clip["durationUs"]))
	track["clips"] = append(list(track["clips"]), duplicate)
	return nil
}

func withoutClipTransitions(transitions []any, id string) []any {
	kept := []any{}
	for _, item := range transitions {
		edge := object(item)
		if edge["fromClipId"] != id && edge["toClipId"] != id {
			kept = append(kept, edge)
		}
	}
	return kept
}

func deleteClip(value map[string]any, id string, ripple bool) error {
	track, removed, err := removeClip(value, id)
	if err != nil {
		return err
	}
	value["transitions"] = withoutClipTransitions(list(value["transitions"]), id)
	if !ripple {
		return nil
	}
	duration := number(removed["durationUs"])
	end := number(removed["timelineStartUs"]) + duration
	for _, item := range list(track["clips"]) {
		clip := object(item)
		if start := number(clip["timelineStartUs"]); start >= end {
			clip["timelineStartUs"] = integer(start - duration)
		}
	}
	return nil
}

func linkClips(value, op map[string]any) error {
	for _, id := range list(op["clipIds"]) {
		_, clip, err := findClip(value, text(id))
		if err != nil {
			return err
		}
		clip["linkGroupId"] = op["linkGroupId"]
	}
	return nil
}

func unlinkClips(value map[string]any, id string) error {
	_, clip, err := findClip(value, id)
	if err != nil {
		return err
	}
	group := text(clip["linkGroupId"])
	delete(clip, "linkGroupId")
	if group == "" {
		return nil
	}
	for _, track := range list(value["tracks"]) {
		for _, item := range list(object(track)["clips"]) {
			member := object(item)
			if text(member["linkGroupId"]) == group {
				delete(member, "linkGroupId")
			}
		}
	}
	return nil
}
