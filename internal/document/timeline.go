// Package document owns Video timeline compatibility and pure edit rules.
package document

import (
	"bytes"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"math"
	"slices"
	"strconv"
)

type Document struct{ Value map[string]any }

func object(value any) map[string]any { out, _ := value.(map[string]any); return out }
func list(value any) []any            { out, _ := value.([]any); return out }
func number(value any) int64 {
	if n, ok := value.(json.Number); ok {
		var out jsonio.Integer64
		_ = out.UnmarshalJSON([]byte(n.String()))
		return int64(out)
	}
	return 0
}
func invalid(message string) error { return fault.New(422, "invalid_timeline", message) }
func Normalize(raw []byte) (Document, error) {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&value) != nil || value == nil {
		return Document{}, invalid("时间轴内容无效")
	}
	clips := map[string]map[string]any{}
	for _, trackValue := range list(value["tracks"]) {
		for _, clipValue := range list(object(trackValue)["clips"]) {
			clip := object(clipValue)
			id, _ := clip["id"].(string)
			clips[id] = clip
		}
	}
	kept := []any{}
	for _, itemValue := range list(value["transitions"]) {
		item := object(itemValue)
		placement, _ := item["placement"].(string)
		if placement == "between" {
			kept = append(kept, item)
			continue
		}
		field, idField, direction := "transitionIn", "toClipId", "in"
		if placement == "out" {
			field, idField, direction = "transitionOut", "fromClipId", "out"
		} else if placement != "in" {
			continue
		}
		id, _ := item[idField].(string)
		clip := clips[id]
		kind, _ := item["kind"].(string)
		if clip != nil && slices.Contains([]string{"cut", "crossfade", "fade-black", "fade-white", "wipe", "wipe-left", "wipe-right", "zoom", "blur", "spin-blur", "whip-pan", "light-leak", "flash", "page-curl", "audio-crossfade"}, kind) {
			edge := map[string]any{"kind": kind, "durationUs": json.Number("0"), "direction": direction, "easing": "linear"}
			for _, name := range []string{"durationUs", "direction", "easing"} {
				if supplied, ok := item[name]; ok {
					edge[name] = supplied
				}
			}
			clip[field] = edge
		}
	}
	value["transitions"] = kept
	for _, item := range kept {
		if err := normalizeEffect(object(item)); err != nil {
			return Document{}, err
		}
	}
	for _, track := range list(value["tracks"]) {
		for _, clipValue := range list(object(track)["clips"]) {
			clip := object(clipValue)
			for _, field := range []string{"transitionIn", "transitionOut"} {
				if effect := object(clip[field]); effect != nil {
					if err := normalizeEffect(effect); err != nil {
						return Document{}, err
					}
				}
			}
		}
	}
	normalized, err := contracts.Read("VideoEditorTimelineDocument", value)
	if err != nil {
		return Document{}, err
	}
	decoder = json.NewDecoder(bytes.NewReader(normalized))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return Document{}, err
	}
	if err := normalizeTimes(value); err != nil {
		return Document{}, err
	}
	d := Document{Value: value}
	if err := d.normalize(); err != nil {
		return Document{}, err
	}
	return d, nil
}
func (d Document) JSON() (json.RawMessage, error) { return json.Marshal(d.Value) }
func (d Document) Tracks() []any                  { return list(d.Value["tracks"]) }
func (d Document) Duration() (int64, error) {
	var end int64
	for _, track := range d.Tracks() {
		for _, clipValue := range list(object(track)["clips"]) {
			clip := object(clipValue)
			start, duration := number(clip["timelineStartUs"]), number(clip["durationUs"])
			if start < 0 || duration < 0 || start > math.MaxInt64-duration {
				return 0, invalid("时间轴时长超出范围")
			}
			end = max(end, start+duration)
		}
	}
	return end, nil
}
func (d Document) HasClips() bool {
	for _, track := range d.Tracks() {
		if len(list(object(track)["clips"])) > 0 {
			return true
		}
	}
	return false
}
func (d Document) AssetIDs() []string {
	seen := map[string]bool{}
	for _, track := range d.Tracks() {
		for _, clip := range list(object(track)["clips"]) {
			for _, field := range []string{"assetId", "fontAssetId"} {
				if id, ok := object(clip)[field].(string); ok && id != "" {
					seen[id] = true
				}
			}
		}
	}
	out := []string{}
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
func (d Document) normalize() error {
	if _, err := d.Duration(); err != nil {
		return err
	}
	organization := object(d.Value["assetOrganization"])
	folderIDs, names, assets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	checkAssets := func(values []any) error {
		for _, value := range values {
			id, ok := value.(string)
			if !ok || textutil.Trim(id) == "" || len([]rune(id)) > 64 || assets[id] {
				return invalid("同一素材只能出现在一个有效文件夹位置")
			}
			assets[id] = true
		}
		return nil
	}
	if err := checkAssets(list(organization["rootAssetIds"])); err != nil {
		return err
	}
	for _, folderValue := range list(organization["folders"]) {
		folder := object(folderValue)
		id, _ := folder["id"].(string)
		name, _ := folder["name"].(string)
		name = textutil.Trim(name)
		folded := textutil.Fold(name)
		if name == "" || folderIDs[id] || names[folded] {
			return invalid("素材文件夹标识或名称重复")
		}
		folderIDs[id], names[folded] = true, true
		folder["name"] = name
		if err := checkAssets(list(folder["assetIds"])); err != nil {
			return err
		}
	}
	// Audio seam duration follows the actual overlap on one audio track.
	type positioned struct {
		track string
		kind  string
		clip  map[string]any
	}
	byID := map[string]positioned{}
	for _, trackValue := range d.Tracks() {
		track := object(trackValue)
		for _, clipValue := range list(track["clips"]) {
			clip := object(clipValue)
			if err := validateClip(clip); err != nil {
				return err
			}
			id, _ := clip["id"].(string)
			byID[id] = positioned{track: track["id"].(string), kind: track["kind"].(string), clip: clip}
		}
	}
	for _, transitionValue := range list(d.Value["transitions"]) {
		transition := object(transitionValue)
		if transition["fromClipId"] == transition["toClipId"] {
			return invalid("接缝转场必须引用两个不同的 Clip")
		}
		kind, _ := transition["kind"].(string)
		if !slices.Contains([]string{"audio-crossfade", "audio-equal-power", "audio-dip", "audio-filter-sweep"}, kind) {
			continue
		}
		from, _ := transition["fromClipId"].(string)
		to, _ := transition["toClipId"].(string)
		left, lok := byID[from]
		right, rok := byID[to]
		if !lok || !rok || left.track != right.track || left.kind != "audio" {
			continue
		}
		start := max(number(left.clip["timelineStartUs"]), number(right.clip["timelineStartUs"]))
		stop := min(number(left.clip["timelineStartUs"])+number(left.clip["durationUs"]), number(right.clip["timelineStartUs"])+number(right.clip["durationUs"]))
		if stop > start {
			transition["durationUs"] = json.Number(strconv.FormatInt(stop-start, 10))
		}
	}
	_, err := d.Duration()
	return err
}
