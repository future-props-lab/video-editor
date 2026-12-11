package document

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"math"
)

// TextClip uses the same normalized DTO as exact frames and export.
func (d Document) TextClip(id string) (map[string]any, []string, error) {
	for _, track := range d.Tracks() {
		for _, item := range list(object(track)["clips"]) {
			clip := object(item)
			if clip["id"] == id && clip["kind"] == "text" {
				ids := []string{}
				if font := text(clip["fontAssetId"]); font != "" {
					ids = append(ids, font)
				}
				return clip, ids, nil
			}
		}
	}
	return nil, nil, fault.New(404, "not_found", "文字片段不存在")
}

type AudioWindow struct {
	AssetID        string  `json:"asset_id"`
	DurationUS     int64   `json:"duration_us"`
	ReferenceEndUS int64   `json:"reference_end_us"`
	SearchEndUS    int64   `json:"search_end_us"`
	Rate           float64 `json:"rate"`
}

func (d Document) AudioPairAsset(from, to string) (string, error) {
	_, source, _, err := audioPair(d.Value, map[string]any{"fromClipId": from, "toClipId": to}, true)
	if err != nil {
		return "", err
	}
	return text(source["assetId"]), nil
}
func (d Document) AudioWindow(from, to string, duration int64) (AudioWindow, error) {
	_, source, target, err := audioPair(d.Value, map[string]any{"fromClipId": from, "toClipId": to}, true)
	if err != nil {
		return AudioWindow{}, err
	}
	rate := func(c map[string]any) float64 {
		v := decimal(c["playbackRate"])
		if v == 0 {
			return 1
		}
		return v
	}
	end := float64(number(source["sourceInUs"])) + math.Floor(float64(number(source["durationUs"]))*rate(source))
	span := math.Floor(float64(number(target["durationUs"])) * rate(target))
	if end <= 0 || end > float64(duration) || float64(number(target["sourceInUs"]))+span > float64(duration) {
		return AudioWindow{}, editError("invalid_source_range", "音频源范围无效或超出分析限制")
	}
	return AudioWindow{AssetID: text(source["assetId"]), DurationUS: duration, ReferenceEndUS: int64(end), SearchEndUS: duration - int64(span) + 2_000_000, Rate: rate(target)}, nil
}

// RemapReferences changes every declared portable file slot and no opaque IDs.
func (d Document) RemapReferences(ids map[string]string) (Document, error) {
	value, err := cloneObject(d.Value)
	if err != nil {
		return Document{}, err
	}
	remap := func(id string) (string, error) {
		target, ok := ids[id]
		if !ok {
			return "", invalid("工程包缺少引用素材")
		}
		return target, nil
	}
	for _, t := range list(value["tracks"]) {
		for _, c := range list(object(t)["clips"]) {
			clip := object(c)
			for _, key := range []string{"assetId", "fontAssetId"} {
				if id := text(clip[key]); id != "" {
					target, e := remap(id)
					if e != nil {
						return Document{}, e
					}
					clip[key] = target
				}
			}
		}
	}
	org := object(value["assetOrganization"])
	groups := []map[string]any{org}
	for _, f := range list(org["folders"]) {
		groups = append(groups, object(f))
	}
	for _, g := range groups {
		for _, key := range []string{"rootAssetIds", "assetIds"} {
			if items, ok := g[key].([]any); ok {
				for i, item := range items {
					target, e := remap(text(item))
					if e != nil {
						return Document{}, e
					}
					items[i] = target
				}
				g[key] = items
			}
		}
	}
	raw, e := json.Marshal(value)
	if e != nil {
		return Document{}, e
	}
	return Normalize(raw)
}
