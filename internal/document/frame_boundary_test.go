package document

import (
	"errors"
	"fmt"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestEmptyAndShortTimelineFrameBounds(t *testing.T) {
	for _, duration := range []int64{0, 1, 500_000, 999_999} {
		t.Run(fmt.Sprint(duration), func(t *testing.T) {
			clips := "[]"
			if duration > 0 {
				clips = fmt.Sprintf(`[{"id":"short","trackId":"v","kind":"color","name":"Short","color":"#000000","timelineStartUs":0,"durationUs":%d}]`, duration)
			}
			doc, err := ValidateWrite([]byte(fmt.Sprintf(`{"tracks":[{"id":"v","kind":"visual","name":"V","order":0,"clips":%s}]}`, clips)))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := doc.Duration(); err != nil || got != duration {
				t.Fatal("content duration changed", got, err)
			}
			if err := doc.CheckFrame(duration, 960, ""); err != nil {
				t.Fatal("exact content endpoint must be allowed", err)
			}
			var problem *fault.Error
			if err := doc.CheckFrame(duration+1, 960, ""); !errors.As(err, &problem) || problem.Status != 422 || problem.Code != "invalid_time" {
				t.Fatal("beyond content endpoint must remain invalid_time", err)
			}
		})
	}
}

// UI quantization must not be compensated by relaxing the integer-us guard.
func TestExactMediaEndInsertion(t *testing.T) {
	for _, end := range []int64{5_000_000, 5_012_345, 5_020_000} {
		t.Run(fmt.Sprint(end), func(t *testing.T) {
			original, err := ValidateWrite([]byte(fmt.Sprintf(`{"settings":{"fps":60},"tracks":[{"id":"v","kind":"visual","name":"V","order":0,"clips":[{"id":"image","trackId":"v","kind":"image","name":"I","assetId":"image-asset","timelineStartUs":0,"durationUs":%d}]}]}`, end)))
			if err != nil {
				t.Fatal(err)
			}
			insert := func(start int64) Batch {
				return editBatch(t, fmt.Sprintf(`{"type":"addClip","clip":{"id":"black","trackId":"v","kind":"color","name":"B","color":"#000000","timelineStartUs":%d,"durationUs":3000000}}`, start))
			}
			for _, start := range []int64{end - 50, end - 1} {
				candidate, err := original.Apply(insert(start))
				requireEditError(t, candidate, err, "clip_overlap")
			}
			added, err := original.Apply(insert(end))
			if err != nil {
				t.Fatal(err)
			}
			restored, err := added.Apply(editBatch(t, `{"type":"removeClip","clipId":"black"}`))
			if err != nil || !same(restored.Value, original.Value) {
				t.Fatal("undo changed original", err)
			}
			redone, err := restored.Apply(insert(end))
			if err != nil || !same(redone.Value, added.Value) {
				t.Fatal("redo changed seam", err)
			}
			if len(added.FrameAssets(end-1)) != 1 || len(added.FrameAssets(end)) != 0 {
				t.Fatal("exclusive image boundary differs from exact frame lookup")
			}
		})
	}
}
