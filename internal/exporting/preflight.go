package exporting

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/document"
)

type AssetFact struct {
	FingerprintMissing          bool
	ID, Fingerprint, Processing string
	Revision                    int64
}
type Snapshot struct {
	Document json.RawMessage
	Revision int64
	Assets   []AssetFact
}
type Issue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	StartUS *int64 `json:"startUs"`
	EndUS   *int64 `json:"endUs"`
}
type Preview struct {
	Ready       bool    `json:"ready"`
	Revision    int64   `json:"revision"`
	Preset      string  `json:"preset"`
	DurationUS  int64   `json:"durationUs"`
	Frames      int64   `json:"frameCount"`
	Fingerprint string  `json:"fingerprint"`
	Blockers    []Issue `json:"blockers"`
	Warnings    []Issue `json:"warnings"`
}

func numeric(value any) int64 {
	raw, _ := json.Marshal(value)
	var result jsonio.Integer64
	_ = result.UnmarshalJSON(raw)
	return int64(result)
}
func object(value any) map[string]any { out, _ := value.(map[string]any); return out }
func list(value any) []any            { out, _ := value.([]any); return out }
func Preflight(snapshot Snapshot, input PreviewInput) (Preview, error) {
	var result Preview
	if err := input.Validate(); err != nil {
		return result, err
	}
	if snapshot.Revision != int64(input.Expected) {
		return result, fault.Revision(int64(input.Expected), snapshot.Revision, map[string]any{"revision": snapshot.Revision, "document": snapshot.Document})
	}
	doc, err := document.Normalize(snapshot.Document)
	if err != nil {
		return result, err
	}
	total, err := doc.Duration()
	if err != nil {
		return result, err
	}
	start, end := int64(input.StartUS), total
	if input.EndUS != nil {
		end = int64(*input.EndUS)
	}
	result = Preview{Ready: true, Revision: snapshot.Revision, Preset: input.Preset, DurationUS: max(0, end-start), Blockers: []Issue{}, Warnings: []Issue{}}
	if end <= start || end > total {
		result.Blockers = append(result.Blockers, Issue{Code: "invalid_range", Message: "导出范围超出时间轴"})
	}
	ready := map[string]bool{}
	fingerprints := []string{}
	ids := doc.AssetIDs()
	for _, row := range snapshot.Assets {
		if slices.Contains(ids, row.ID) {
			fingerprint := row.Fingerprint
			if row.FingerprintMissing {
				fingerprint = "None"
			}
			fingerprints = append(fingerprints, fmt.Sprintf("%s:%s:%d", row.ID, fingerprint, row.Revision))
			if row.Processing == "ready" {
				ready[row.ID] = true
			}
		}
	}
	slices.Sort(fingerprints)
	for _, id := range ids {
		if !ready[id] {
			result.Blockers = append(result.Blockers, Issue{Code: "asset_not_ready", Message: "素材 " + id + " 尚未处理完成"})
		}
	}
	for _, gap := range visualGaps(doc) {
		if gap[1] > start && gap[0] < end {
			a, b := gap[0], gap[1]
			result.Warnings = append(result.Warnings, Issue{Code: "visual_gap", Message: "该区间没有视觉 Clip，将显示项目底色", StartUS: &a, EndUS: &b})
		}
	}
	raw, err := jsonio.PythonJSONASCIICompact(map[string]any{"revision": snapshot.Revision, "document": snapshot.Document, "assets": fingerprints, "preset": input.Preset, "startUs": start, "endUs": end})
	if err != nil {
		return result, err
	}
	hash := sha256.Sum256(raw)
	result.Fingerprint = hex.EncodeToString(hash[:])
	frames := math.RoundToEven(float64(result.DurationUS) / 1_000_000 * float64(Presets[input.Preset].FPS))
	if frames >= math.MaxInt64 {
		return Preview{}, invalid("导出帧数超出范围")
	}
	result.Frames = int64(frames)
	result.Ready = len(result.Blockers) == 0
	return result, nil
}
func visualGaps(doc document.Document) [][2]int64 {
	total, _ := doc.Duration()
	intervals := [][2]int64{}
	for _, trackValue := range doc.Tracks() {
		track := object(trackValue)
		kind, _ := track["kind"].(string)
		hidden, _ := track["hidden"].(bool)
		if hidden || kind != "visual" && kind != "mixed" {
			continue
		}
		for _, clipValue := range list(track["clips"]) {
			clip := object(clipValue)
			a, b := numeric(clip["timelineStartUs"]), numeric(clip["durationUs"])
			intervals = append(intervals, [2]int64{a, a + b})
		}
	}
	slices.SortFunc(intervals, func(a, b [2]int64) int {
		if a[0] < b[0] {
			return -1
		}
		if a[0] > b[0] {
			return 1
		}
		if a[1] < b[1] {
			return -1
		}
		if a[1] > b[1] {
			return 1
		}
		return 0
	})
	gaps := [][2]int64{}
	var cursor int64
	for _, span := range intervals {
		if span[0] > cursor {
			gaps = append(gaps, [2]int64{cursor, span[0]})
		}
		cursor = max(cursor, span[1])
	}
	if cursor < total {
		gaps = append(gaps, [2]int64{cursor, total})
	}
	return gaps
}
