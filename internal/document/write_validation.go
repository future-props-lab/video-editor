package document

import (
	"math"
	"slices"

	"github.com/future-props-lab/video-editor/internal/contracts"
)

func audioSeam(kind string) bool {
	return slices.Contains([]string{"audio-crossfade", "audio-equal-power", "audio-dip", "audio-filter-sweep"}, kind)
}

type clipPosition struct{ track, clip map[string]any }

func positions(value map[string]any) map[string]clipPosition {
	out := map[string]clipPosition{}
	for _, t := range list(value["tracks"]) {
		track := object(t)
		for _, c := range list(track["clips"]) {
			clip := object(c)
			out[text(clip["id"])] = clipPosition{track, clip}
		}
	}
	return out
}

// ValidateWrite adds editor invariants to the public DTO's read normalization.
// Historical reads must not silently rewrite or reject documents solely because
// a newer editor command would not be allowed to create them.
func ValidateWrite(raw []byte) (Document, error) {
	doc, err := Normalize(raw)
	if err != nil {
		return Document{}, err
	}
	trackIDs, orders, clipIDs := map[string]bool{}, map[int64]bool{}, map[string]bool{}
	for _, t := range doc.Tracks() {
		track := object(t)
		id := text(track["id"])
		if trackIDs[id] {
			return Document{}, invalid("轨道 ID 必须全局唯一")
		}
		trackIDs[id] = true
		if orders[number(track["order"])] {
			return Document{}, editError("duplicate_track_order", "轨道顺序必须唯一")
		}
		orders[number(track["order"])] = true
		clips := list(track["clips"])
		slices.SortStableFunc(clips, func(a, b any) int {
			left, right := object(a), object(b)
			x, y := number(left["timelineStartUs"]), number(right["timelineStartUs"])
			if x < y {
				return -1
			}
			if x > y {
				return 1
			}
			if text(left["id"]) < text(right["id"]) {
				return -1
			}
			if text(left["id"]) > text(right["id"]) {
				return 1
			}
			return 0
		})
		track["clips"] = clips
		var previousEnd int64
		for _, c := range clips {
			clip := object(c)
			id := text(clip["id"])
			if clipIDs[id] {
				return Document{}, invalid("Clip ID 必须全局唯一")
			}
			clipIDs[id] = true
			if text(clip["trackId"]) != text(track["id"]) {
				return Document{}, invalid("Clip 的 trackId 与所在轨道不一致")
			}
			if err := checkTrackKind(track, clip); err != nil {
				return Document{}, err
			}
			start, duration := number(clip["timelineStartUs"]), number(clip["durationUs"])
			if (track["kind"] == "visual" || track["kind"] == "mixed") && start < previousEnd {
				return Document{}, editError("clip_overlap", "同一视觉轨上的 Clip 不能重叠")
			}
			previousEnd = max(previousEnd, start+duration)
			for _, key := range []string{"transitionIn", "transitionOut"} {
				if transition := object(clip[key]); transition != nil {
					if number(transition["durationUs"]) > duration {
						return Document{}, invalid("转场长度不能超过 Clip")
					}
					if track["kind"] == "audio" && transition["kind"] != "audio-crossfade" {
						return Document{}, editError("invalid_transition_kind", "音频轨片段转场只能使用 audio-crossfade")
					}
				}
			}
		}
	}
	byID := positions(doc.Value)
	ids, boundaries := map[string]bool{}, map[[2]string]bool{}
	for _, t := range list(doc.Value["transitions"]) {
		transition := object(t)
		id := text(transition["id"])
		if ids[id] {
			return Document{}, editError("duplicate_transition_id", "转场 ID 必须全局唯一")
		}
		ids[id] = true
		if transition["placement"] != "between" {
			return Document{}, editError("invalid_transition_placement", "独立转场只能用于接缝")
		}
		from, to := text(transition["fromClipId"]), text(transition["toClipId"])
		left, lok := byID[from]
		right, rok := byID[to]
		if !lok || !rok {
			return Document{}, editError("invalid_transition_ref", "接缝转场引用无效")
		}
		if audioSeam(text(transition["kind"])) {
			if left.track["id"] != right.track["id"] || left.track["kind"] != "audio" || left.clip["kind"] != "audio" || right.clip["kind"] != "audio" {
				return Document{}, editError("invalid_transition_track", "音频接缝必须位于同一音频轨")
			}
			clips := list(left.track["clips"])
			adjacent := false
			for i, c := range clips {
				if text(object(c)["id"]) == from && i+1 < len(clips) && text(object(clips[i+1])["id"]) == to {
					adjacent = true
				}
			}
			if !adjacent {
				return Document{}, editError("transition_not_adjacent", "音频接缝必须连接时间顺序相邻的片段")
			}
			if number(left.clip["timelineStartUs"]) >= number(right.clip["timelineStartUs"]) {
				return Document{}, editError("invalid_transition_order", "音频交叉淡化需要前一片段先开始")
			}
			start := max(number(left.clip["timelineStartUs"]), number(right.clip["timelineStartUs"]))
			stop := min(number(left.clip["timelineStartUs"])+number(left.clip["durationUs"]), number(right.clip["timelineStartUs"])+number(right.clip["durationUs"]))
			if stop <= start {
				return Document{}, editError("transition_not_overlapping", "音频交叉淡化需要两个片段重叠")
			}
			if number(transition["durationUs"]) != stop-start {
				return Document{}, editError("invalid_transition_duration", "音频交叉淡化时长必须等于重叠区")
			}
		} else {
			if left.track["id"] != right.track["id"] || (left.track["kind"] != "visual" && left.track["kind"] != "mixed") || !slices.Contains([]string{"video", "image"}, text(left.clip["kind"])) || !slices.Contains([]string{"video", "image"}, text(right.clip["kind"])) {
				return Document{}, editError("invalid_transition_track", "接缝转场必须位于同一视觉轨")
			}
			if number(left.clip["timelineStartUs"])+number(left.clip["durationUs"]) != number(right.clip["timelineStartUs"]) {
				return Document{}, editError("transition_not_adjacent", "接缝转场必须连接相邻 Clip")
			}
			if number(transition["durationUs"]) > min(number(left.clip["durationUs"]), number(right.clip["durationUs"])) {
				return Document{}, editError("transition_too_long", "转场长度不能超过相邻 Clip")
			}
		}
		pair := [2]string{from, to}
		if boundaries[pair] {
			return Document{}, editError("duplicate_transition_edge", "同一接缝不能重复添加转场")
		}
		boundaries[pair] = true
	}
	serialized, err := contracts.NonNull("VideoEditorTimelineDocument", doc.Value)
	if err != nil {
		return Document{}, err
	}
	doc.Value, err = decodeObject(serialized)
	return doc, err
}

func (d Document) ReferenceIDs() []string {
	seen := map[string]bool{}
	for _, id := range d.AssetIDs() {
		seen[id] = true
	}
	organization := object(d.Value["assetOrganization"])
	for _, id := range list(organization["rootAssetIds"]) {
		seen[text(id)] = true
	}
	for _, folder := range list(organization["folders"]) {
		for _, id := range list(object(folder)["assetIds"]) {
			seen[text(id)] = true
		}
	}
	delete(seen, "")
	out := []string{}
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

type AssetFact struct {
	Kind, Processing string
	DurationUS       int64
}

func (d Document) ValidateAssets(facts map[string]AssetFact) error {
	ids := d.ReferenceIDs()
	if len(ids) != len(facts) {
		return editError("invalid_asset", "时间轴或素材编排引用了不属于当前项目的素材")
	}
	for _, id := range ids {
		if _, ok := facts[id]; !ok {
			return editError("invalid_asset", "时间轴或素材编排引用了不属于当前项目的素材")
		}
	}
	for _, track := range d.Tracks() {
		for _, item := range list(object(track)["clips"]) {
			clip := object(item)
			if font := text(clip["fontAssetId"]); font != "" && facts[font].Kind != "font" {
				return editError("invalid_asset_kind", "文字字体必须引用字体素材")
			}
			if id := text(clip["assetId"]); id != "" {
				fact := facts[id]
				allowed := map[string][]string{"video": {"video"}, "image": {"image"}, "audio": {"audio", "video"}}[text(clip["kind"])]
				if !slices.Contains(allowed, fact.Kind) {
					return editError("invalid_asset_kind", "Clip 类型与素材类型不匹配")
				}
				rate := 1.0
				if clip["playbackRate"] != nil {
					rate = decimal(clip["playbackRate"])
				}
				used := math.Floor(float64(number(clip["durationUs"])) * rate)
				if fact.DurationUS != 0 && clip["sourceLoop"] != true && (used >= float64(math.MaxInt64) || number(clip["sourceInUs"]) > fact.DurationUS || int64(used) > fact.DurationUS-number(clip["sourceInUs"])) {
					return editError("invalid_source_range", "Clip 源区间超出素材时长")
				}
			}
		}
	}
	return nil
}
