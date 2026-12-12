package document

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func editFixture(t *testing.T) Document {
	t.Helper()
	d, err := ValidateWrite([]byte(`{"tracks":[
 {"id":"v","kind":"visual","name":"Visual","order":0,"clips":[
 {"id":"a","trackId":"v","kind":"video","name":"A","timelineStartUs":0,"durationUs":200000,"assetId":"original-a"},
 {"id":"b","trackId":"v","kind":"video","name":"B","timelineStartUs":200000,"durationUs":200000,"assetId":"original-b"}]},
 {"id":"other","kind":"visual","name":"Other","order":1,"clips":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func editBatch(t *testing.T, ops string) Batch {
	t.Helper()
	b, err := DecodeBatch([]byte(`{"expectedRevision":1,"requestId":"synthetic-edit","operations":[` + ops + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func requireEditError(t *testing.T, d Document, err error, code string) {
	t.Helper()
	var problem *fault.Error
	if d.Value != nil || !errors.As(err, &problem) || problem.Status != 422 || problem.Code != code {
		t.Fatalf("want 422 %s and no candidate, got %v (candidate %t)", code, err, d.Value != nil)
	}
}

func TestMergeReceiptIsolation(t *testing.T) {
	const apply = `{"type":"applyClipMerge","taskId":"merge-task","newClipId":"merged"}`
	const undo = `{"type":"undoClipMerge","taskId":"merge-task","newClipId":"merged"}`
	const edit = `{"type":"updateClip","clipId":"a","patch":{"name":"changed"}}`
	const changeEdge = `{"type":"updateTransition","transitionId":"seam","patch":{"durationUs":30000}}`
	d := editFixture(t)
	d, err := d.Apply(editBatch(t, `{"type":"addTransition","transition":{"id":"seam","kind":"crossfade","placement":"between","fromClipId":"a","toClipId":"b","durationUs":50000}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(list(d.Value["transitions"])) != 1 {
		t.Fatal("missing test seam")
	}
	source, err := d.MergeSelection([]string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	contexts := map[string]map[string]any{"merge-task": {"source": source, "name": "Output", "assetId": "result"}}
	before, _ := json.Marshal(contexts)
	merge := editBatch(t, apply)
	missing, err := d.Apply(merge)
	requireEditError(t, missing, err, "merge_not_ready")
	merged, err := d.ApplyWithMerges(merge, contexts)
	if err != nil || !slices.Equal(merged.FrameAssets(0), []string{"result"}) {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, ops, code string }{
		{"locked undo", `{"type":"updateTrack","trackId":"v","patch":{"locked":true}},` + undo, "merge_result_changed"},
		{"restore and edit", undo + "," + edit, ""},
		{"failure after edit", undo + "," + edit + "," + changeEdge + `,{"type":"removeClip","clipId":"missing"}`, "clip_not_found"},
		{"reapply stale transition", undo + "," + changeEdge + "," + apply, "merge_source_changed"},
		{"reapply stale result", undo + "," + edit + "," + apply, "merge_source_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fresh map[string]map[string]any
			dec := json.NewDecoder(bytes.NewReader(before))
			dec.UseNumber()
			if err := dec.Decode(&fresh); err != nil {
				t.Fatal(err)
			}
			result, err := merged.ApplyWithMerges(editBatch(t, tc.ops), fresh)
			after, _ := json.Marshal(fresh)
			if !bytes.Equal(before, after) {
				t.Error("undo exposed mutable task receipt to later operations")
			}
			if tc.code != "" {
				requireEditError(t, result, err, tc.code)
			} else if err != nil || positions(result.Value)["a"].clip["name"] != "changed" {
				t.Fatal("restored clip not edited", err)
			}
		})
	}
	restored, err := merged.ApplyWithMerges(editBatch(t, undo), contexts)
	if err != nil || !same(restored.Value, d.Value) {
		t.Fatal("undo did not restore source", err)
	}
	redone, err := restored.ApplyWithMerges(merge, contexts)
	if err != nil || !same(redone.Value, merged.Value) {
		t.Fatal("redo changed merge", err)
	}
}

func TestBatchTrackAndLinkGuards(t *testing.T) {
	const move = `{"type":"moveClip","clipId":"b","trackId":"other","timelineStartUs":0}`
	const link = `{"type":"linkClips","clipIds":["a","b"],"linkGroupId":"pair"}`
	const lock = `{"type":"updateTrack","trackId":"other","patch":{"locked":true}}`
	const unlink = `{"type":"unlinkClips","clipId":"a"}`
	d := editFixture(t)
	before, _ := d.JSON()
	for _, tc := range []struct{ name, ops, code string }{
		{"locked group", move + "," + link + "," + lock + "," + unlink, "track_locked"},
		{"locked target before missing clip", lock + `,{"type":"moveClip","clipId":"missing","trackId":"other","timelineStartUs":0}`, "track_locked"},
		{"missing clip before missing target", `{"type":"moveClip","clipId":"missing","trackId":"missing","timelineStartUs":0}`, "clip_not_found"},
		{"failed move after detach", `{"type":"moveClip","clipId":"a","trackId":"missing","timelineStartUs":0}`, "track_not_found"},
		{"partially resolved group", `{"type":"linkClips","clipIds":["a","missing"],"linkGroupId":"pair"}`, "clip_not_found"},
		{"final validation", move + `,{"type":"moveClip","clipId":"b","trackId":"v","timelineStartUs":0}`, "clip_overlap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := editBatch(t, tc.ops)
			ops, _ := b.OperationsJSON()
			candidate, err := d.Apply(b)
			requireEditError(t, candidate, err, tc.code)
			after, _ := d.JSON()
			commands, _ := b.OperationsJSON()
			if !bytes.Equal(before, after) || !bytes.Equal(ops, commands) {
				t.Fatal("failed batch mutated its inputs")
			}
		})
	}
	b := editBatch(t, move+","+link+","+lock+`,{"type":"updateTrack","trackId":"other","patch":{"locked":false}},`+unlink)
	out, err := d.Apply(b)
	if err != nil {
		t.Fatal(err)
	}
	clips := positions(out.Value)
	if clips["b"].track["id"] != "other" || text(clips["a"].clip["linkGroupId"]) != "" || text(clips["b"].clip["linkGroupId"]) != "" {
		t.Fatal("unlink failed across tracks")
	}
	for _, refs := range [][]string{out.FrameAssets(0), out.ReferenceIDs(), out.AssetIDs()} {
		if !slices.Equal(refs, []string{"original-a", "original-b"}) {
			t.Fatal("preview and export references diverged", refs)
		}
	}
	after, _ := d.JSON()
	if !bytes.Equal(before, after) {
		t.Fatal("successful batch mutated the original")
	}
}
