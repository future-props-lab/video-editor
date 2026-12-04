package document

import "slices"

// FrameAssets matches the original compositor's active clips, including both
// handles of an active seam. Hidden and audio tracks do not disclose originals.
func (d Document) FrameAssets(timeUS int64) []string {
	needed := map[string]bool{}
	for _, item := range d.Tracks() {
		track := object(item)
		if track["hidden"] == true || (track["kind"] != "visual" && track["kind"] != "mixed") {
			continue
		}
		clips := map[string]map[string]any{}
		for _, item := range list(track["clips"]) {
			clip := object(item)
			clips[text(clip["id"])] = clip
		}
		involved := map[string]bool{}
		for _, item := range list(d.Value["transitions"]) {
			transition := object(item)
			from, to := text(transition["fromClipId"]), text(transition["toClipId"])
			right := clips[to]
			if transition["placement"] != "between" || clips[from] == nil || right == nil {
				continue
			}
			half := max(int64(1), number(transition["durationUs"])/2)
			center := number(right["timelineStartUs"])
			if timeUS >= center-half && timeUS-center < half {
				involved[from] = true
				involved[to] = true
			}
		}
		for id, clip := range clips {
			start, duration := number(clip["timelineStartUs"]), number(clip["durationUs"])
			if !involved[id] && !(timeUS >= start && timeUS-start < duration) {
				continue
			}
			if clip["kind"] == "image" || clip["kind"] == "video" {
				if asset := text(clip["assetId"]); asset != "" {
					needed[asset] = true
				}
			}
			if clip["kind"] == "text" {
				if font := text(clip["fontAssetId"]); font != "" {
					needed[font] = true
				}
			}
		}
	}
	out := []string{}
	for id := range needed {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
func (d Document) CheckFrame(timeUS int64, width int, compare string) error {
	if width < 320 || width > 1920 || timeUS < 0 {
		return invalid("预览尺寸或时间无效")
	}
	duration, err := d.Duration()
	if err != nil {
		return err
	}
	if timeUS > duration {
		return editError("invalid_time", "预览时间超出时间轴")
	}
	if compare != "" {
		valid := false
		for _, t := range d.Tracks() {
			for _, item := range list(object(t)["clips"]) {
				clip := object(item)
				if text(clip["id"]) == compare && object(clip["chromaKey"])["enabled"] == true {
					valid = true
				}
			}
		}
		if !valid {
			return editError("invalid_compare_clip", "对比片段不存在或未启用抠像")
		}
	}
	return nil
}
