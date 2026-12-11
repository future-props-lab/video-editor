package document

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type Batch struct {
	Expected   int64
	Request    string
	Operations []map[string]any
}

func decodeObject(raw []byte) (map[string]any, error) {
	var out map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) || d.Decode(&out) != nil || out == nil {
		return nil, invalid("需要 JSON 对象")
	}
	return out, nil
}
func cloneObject(value map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return decodeObject(raw)
}
func text(value any) string                { out, _ := value.(string); return out }
func integer(value int64) json.Number      { return json.Number(strconv.FormatInt(value, 10)) }
func editError(code, message string) error { return fault.New(422, code, message) }

func DecodeBatch(raw json.RawMessage) (Batch, error) {
	value, err := decodeObject(raw)
	if err != nil {
		return Batch{}, err
	}
	// Transition aliases run before static defaults; otherwise a missing legacy
	// wipe-right direction would acquire "left" before it can be normalized.
	for _, item := range list(value["operations"]) {
		op := object(item)
		if transition := object(op["transition"]); transition != nil {
			if err := normalizeEffect(transition); err != nil {
				return Batch{}, err
			}
		}
		clips := []any{}
		if clip := object(op["clip"]); clip != nil {
			clips = append(clips, clip)
		}
		clips = append(clips, list(object(op["track"])["clips"])...)
		clips = append(clips, list(op["clips"])...)
		for _, item := range clips {
			clip := object(item)
			for _, key := range []string{"transitionIn", "transitionOut"} {
				if transition := object(clip[key]); transition != nil {
					if err := normalizeEffect(transition); err != nil {
						return Batch{}, err
					}
				}
			}
		}
	}
	normalized, err := contracts.NonNull("VideoEditorTimelineBatchIn", value)
	if err != nil {
		return Batch{}, err
	}
	value, err = decodeObject(normalized)
	if err != nil {
		return Batch{}, err
	}
	if err := normalizeTimes(map[string]any{"expectedRevisionUs": value["expectedRevision"]}); err != nil {
		return Batch{}, err
	}
	batch := Batch{Expected: number(value["expectedRevision"]), Request: text(value["requestId"]), Operations: []map[string]any{}}
	for _, item := range list(value["operations"]) {
		op := object(item)
		kind := text(op["type"])
		if kind == "setAssetOrganization" {
			raw, _ := json.Marshal(map[string]any{"assetOrganization": op["organization"]})
			doc, err := Normalize(raw)
			if err != nil {
				return Batch{}, err
			}
			op["organization"] = doc.Value["assetOrganization"]
		}
		for _, key := range []string{"timelineStartUs", "durationUs", "sourceInUs", "atUs", "fadeDurationUs"} {
			if value, ok := op[key]; ok {
				part := map[string]any{key: value}
				if err := normalizeTimes(part); err != nil {
					return Batch{}, err
				}
				op[key] = part[key]
			}
		}
		if strings.HasSuffix(kind, "Keyframe") {
			if ((kind == "addKeyframe" || kind == "updateKeyframe") && object(op["keyframe"]) == nil) || (kind == "removeKeyframe" && text(op["keyframeId"]) == "") {
				return Batch{}, invalid("关键帧操作字段不完整")
			}
		}
		if kind == "splitClip" {
			ids := object(op["linkedNewClipIds"])
			seen := map[string]bool{}
			if len(ids) > 100 {
				return Batch{}, invalid("关联分割过多")
			}
			for key, value := range ids {
				if strings.TrimSpace(key) == "" || strings.TrimSpace(text(value)) == "" || seen[text(value)] {
					return Batch{}, invalid("关联分割标识无效或重复")
				}
				seen[text(value)] = true
			}
		}
		if kind == "restoreClipStates" {
			seen := map[string]bool{}
			for _, item := range list(op["clips"]) {
				clip := object(item)
				id := text(clip["id"])
				if seen[id] {
					return Batch{}, invalid("恢复片段 ID 不得重复")
				}
				seen[id] = true
			}
		}
		for _, key := range []string{"clip", "track"} {
			if item := object(op[key]); item != nil {
				if key == "clip" {
					if err := validateClip(item); err != nil {
						return Batch{}, err
					}
				}
			}
		}
		batch.Operations = append(batch.Operations, op)
	}
	return batch, nil
}
func (b Batch) OperationsJSON() (json.RawMessage, error) { return json.Marshal(b.Operations) }
func findTrack(value map[string]any, id string) (map[string]any, error) {
	for _, item := range list(value["tracks"]) {
		track := object(item)
		if text(track["id"]) == id {
			return track, nil
		}
	}
	return nil, editError("track_not_found", "找不到指定轨道")
}
func findClip(value map[string]any, id string) (map[string]any, map[string]any, error) {
	for _, item := range list(value["tracks"]) {
		track := object(item)
		for _, c := range list(track["clips"]) {
			clip := object(c)
			if text(clip["id"]) == id {
				return track, clip, nil
			}
		}
	}
	return nil, nil, editError("clip_not_found", "找不到指定 Clip")
}
func removeClip(value map[string]any, id string) (map[string]any, map[string]any, error) {
	track, clip, err := findClip(value, id)
	if err != nil {
		return nil, nil, err
	}
	items := list(track["clips"])
	for index, item := range items {
		if text(object(item)["id"]) == id {
			track["clips"] = slices.Delete(items, index, index+1)
			break
		}
	}
	return track, clip, nil
}
func copyAllowed(target, patch map[string]any, keys []string) {
	for _, key := range keys {
		if value, ok := patch[key]; ok {
			target[key] = value
		}
	}
}
func checkTrackKind(track, clip map[string]any) error {
	kind, c := text(track["kind"]), text(clip["kind"])
	if (kind == "mixed" && c != "video" && c != "image") || (kind == "audio" && c != "audio") || (kind == "visual" && c == "audio") {
		return editError("invalid_track_kind", "Clip 类型与轨道不匹配")
	}
	return nil
}

func guardTracks(value, op map[string]any) error {
	kind := text(op["type"])
	guarded, groups := map[string]bool{}, map[string]bool{}
	for _, id := range list(op["clipIds"]) {
		guarded[text(id)] = true
	}
	if id := text(op["clipId"]); id != "" {
		guarded[id] = true
	}
	if kind == "alignAudioSeam" || kind == "setAudioTransition" {
		guarded[text(op["fromClipId"])] = true
		guarded[text(op["toClipId"])] = true
	}
	transition := object(op["transition"])
	for _, field := range []string{"fromClipId", "toClipId"} {
		if id := text(transition[field]); id != "" {
			guarded[id] = true
		}
	}
	if id := text(op["transitionId"]); id != "" {
		for _, item := range list(value["transitions"]) {
			t := object(item)
			if text(t["id"]) == id {
				guarded[text(t["fromClipId"])] = true
				guarded[text(t["toClipId"])] = true
			}
		}
	}
	if kind == "restoreClipStates" {
		for _, item := range list(op["clips"]) {
			guarded[text(object(item)["id"])] = true
		}
	}
	for _, item := range list(value["tracks"]) {
		for _, c := range list(object(item)["clips"]) {
			clip := object(c)
			if group := text(clip["linkGroupId"]); guarded[text(clip["id"])] && group != "" {
				groups[group] = true
			}
		}
	}
	for _, item := range list(value["tracks"]) {
		track := object(item)
		if track["locked"] != true {
			continue
		}
		target := text(op["trackId"])
		if target == "" {
			target = text(object(op["clip"])["trackId"])
		}
		touches := text(track["id"]) == target && kind != "updateTrack" && kind != "reorderTrack"
		for _, c := range list(track["clips"]) {
			clip := object(c)
			touches = touches || guarded[text(clip["id"])] || groups[text(clip["linkGroupId"])]
		}
		if touches {
			return editError("track_locked", "轨道已锁定")
		}
	}
	return nil
}

func (d Document) Apply(batch Batch) (Document, error) { return d.ApplyWithMerges(batch, nil) }
func (d Document) ApplyWithMerges(batch Batch, contexts map[string]map[string]any) (Document, error) {
	raw, err := contracts.NonNull("VideoEditorTimelineDocument", d.Value)
	if err != nil {
		return Document{}, err
	}
	value, err := decodeObject(raw)
	if err != nil {
		return Document{}, err
	}
	for _, originalOp := range batch.Operations {
		op, err := cloneObject(originalOp)
		if err != nil {
			return Document{}, err
		}
		if err := guardTracks(value, op); err != nil {
			return Document{}, err
		}
		kind := text(op["type"])
		switch kind {
		case "applyClipMerge", "undoClipMerge":
			if err := applyMerge(value, op, contexts[text(op["taskId"])]); err != nil {
				return Document{}, err
			}
		case "updateSettings":
			copyAllowed(object(value["settings"]), object(op["patch"]), []string{"fps", "backgroundColor", "videoFitPolicyVersion"})
		case "setAssetOrganization":
			value["assetOrganization"] = op["organization"]
		case "addTrack":
			value["tracks"] = append(list(value["tracks"]), op["track"])
		case "updateTrack", "removeTrack", "reorderTrack":
			track, err := findTrack(value, text(op["trackId"]))
			if err != nil {
				return Document{}, err
			}
			if kind == "updateTrack" {
				copyAllowed(track, object(op["patch"]), []string{"name", "locked", "hidden", "muted"})
			} else if kind == "reorderTrack" {
				track["order"] = op["order"]
			} else {
				tracks := list(value["tracks"])
				for i, item := range tracks {
					if text(object(item)["id"]) == text(track["id"]) {
						value["tracks"] = slices.Delete(tracks, i, i+1)
						break
					}
				}
			}
		case "addClip":
			clip := object(op["clip"])
			track, err := findTrack(value, text(clip["trackId"]))
			if err != nil {
				return Document{}, err
			}
			if err := checkTrackKind(track, clip); err != nil {
				return Document{}, err
			}
			track["clips"] = append(list(track["clips"]), clip)
		case "updateClip":
			_, clip, err := findClip(value, text(op["clipId"]))
			if err != nil {
				return Document{}, err
			}
			copyAllowed(clip, object(op["patch"]), []string{"name", "text", "color", "fontAssetId", "fontSize", "textColor", "textMaxWidth", "textStyle", "volume", "muted", "fitMode", "heightPercent", "transform", "chromaKey", "timedEffects"})
		case "moveClip":
			old, clip, err := removeClip(value, text(op["clipId"]))
			if err != nil {
				return Document{}, err
			}
			target, err := findTrack(value, text(op["trackId"]))
			if err != nil {
				return Document{}, err
			}
			if text(old["kind"]) == "mixed" && text(target["kind"]) != "mixed" && text(clip["kind"]) == "video" {
				return Document{}, editError("invalid_track_kind", "Clip 类型与轨道不匹配")
			}
			if err := checkTrackKind(target, clip); err != nil {
				return Document{}, err
			}
			clip["trackId"], clip["timelineStartUs"] = op["trackId"], op["timelineStartUs"]
			target["clips"] = append(list(target["clips"]), clip)
		case "removeClip", "rippleDelete":
			track, removed, err := removeClip(value, text(op["clipId"]))
			if err != nil {
				return Document{}, err
			}
			id := text(removed["id"])
			kept := []any{}
			for _, item := range list(value["transitions"]) {
				t := object(item)
				if t["fromClipId"] != id && t["toClipId"] != id {
					kept = append(kept, t)
				}
			}
			value["transitions"] = kept
			if kind == "rippleDelete" {
				end := number(removed["timelineStartUs"]) + number(removed["durationUs"])
				for _, item := range list(track["clips"]) {
					clip := object(item)
					if number(clip["timelineStartUs"]) >= end {
						clip["timelineStartUs"] = integer(number(clip["timelineStartUs"]) - number(removed["durationUs"]))
					}
				}
			}
		case "duplicateClip":
			track, clip, err := findClip(value, text(op["clipId"]))
			if err != nil {
				return Document{}, err
			}
			duplicate, err := cloneObject(clip)
			if err != nil {
				return Document{}, err
			}
			id := text(op["newClipId"])
			if id == "" {
				id = text(clip["id"]) + "-copy"
			}
			duplicate["id"] = id
			duplicate["timelineStartUs"] = integer(number(clip["timelineStartUs"]) + number(clip["durationUs"]))
			track["clips"] = append(list(track["clips"]), duplicate)
		case "linkClips":
			for _, id := range list(op["clipIds"]) {
				_, clip, err := findClip(value, text(id))
				if err != nil {
					return Document{}, err
				}
				clip["linkGroupId"] = op["linkGroupId"]
			}
		case "unlinkClips":
			_, clip, err := findClip(value, text(op["clipId"]))
			if err != nil {
				return Document{}, err
			}
			group := text(clip["linkGroupId"])
			delete(clip, "linkGroupId")
			if group != "" {
				for _, track := range list(value["tracks"]) {
					for _, item := range list(object(track)["clips"]) {
						c := object(item)
						if text(c["linkGroupId"]) == group {
							delete(c, "linkGroupId")
						}
					}
				}
			}
		default:
			if err := applyClipOperation(value, op); err != nil {
				return Document{}, err
			}
		}
	}
	for _, op := range batch.Operations {
		if slices.Contains([]string{"moveClip", "trimClip", "restoreClipStates"}, text(op["type"])) {
			reconcileAudioCrossfades(value)
			break
		}
	}
	raw, err = json.Marshal(value)
	if err != nil {
		return Document{}, err
	}
	return ValidateWrite(raw)
}
