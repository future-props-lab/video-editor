package projectassets

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func removalObject(raw json.RawMessage) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil || m == nil {
		return nil, mediaInvalid("时间轴内容无效")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, mediaInvalid("时间轴内容无效")
	}
	return m, nil
}
func removalList(value any) ([]any, error) {
	if value == nil {
		return []any{}, nil
	}
	out, ok := value.([]any)
	if !ok {
		return nil, mediaInvalid("时间轴列表内容无效")
	}
	return out, nil
}

// RemoveAssetPlacement implements Source uses_file/without_file on a detached
// document. A live clip/font reference is rejected; organization membership
// alone is removed only after the caller has passed all original pin guards.
func RemoveAssetPlacement(raw json.RawMessage, asset string) (json.RawMessage, bool, error) {
	m, err := removalObject(raw)
	if err != nil {
		return nil, false, err
	}
	tracks, err := removalList(m["tracks"])
	if err != nil {
		return nil, false, err
	}
	for _, track := range tracks {
		t, ok := track.(map[string]any)
		if !ok {
			return nil, false, mediaInvalid("轨道内容无效")
		}
		clips, err := removalList(t["clips"])
		if err != nil {
			return nil, false, err
		}
		for _, clip := range clips {
			c, ok := clip.(map[string]any)
			if !ok {
				return nil, false, mediaInvalid("片段内容无效")
			}
			if c["assetId"] == asset || c["fontAssetId"] == asset {
				return nil, false, fault.New(422, "asset_in_use", "素材仍被时间轴引用")
			}
		}
	}
	organization, ok := m["assetOrganization"].(map[string]any)
	if m["assetOrganization"] != nil && !ok {
		return nil, false, mediaInvalid("素材组织内容无效")
	}
	if organization == nil {
		return append(json.RawMessage{}, raw...), false, nil
	}
	changed := false
	filter := func(value any) ([]any, error) {
		items, err := removalList(value)
		if err != nil {
			return nil, err
		}
		result := []any{}
		for _, v := range items {
			if v == asset {
				changed = true
			} else {
				result = append(result, v)
			}
		}
		return result, nil
	}
	organization["rootAssetIds"], err = filter(organization["rootAssetIds"])
	if err != nil {
		return nil, false, err
	}
	folders, err := removalList(organization["folders"])
	if err != nil {
		return nil, false, err
	}
	for _, value := range folders {
		folder, ok := value.(map[string]any)
		if !ok {
			return nil, false, mediaInvalid("素材文件夹内容无效")
		}
		folder["assetIds"], err = filter(folder["assetIds"])
		if err != nil {
			return nil, false, err
		}
	}
	if !changed {
		return append(json.RawMessage{}, raw...), false, nil
	}
	out, err := json.Marshal(m)
	return out, true, err
}
