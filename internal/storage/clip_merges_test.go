package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/exporting"
	timelinecase "github.com/future-props-lab/video-editor/internal/usecase/timeline"
	"os"
	"testing"
)

func TestRealTransparentMergeApplyUndoAndSourceChange(t *testing.T) {
	s, c, _, _, project, _ := controllerFixture(t, true)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	normalized, published := seedNativeVideoTimeline(t, s, c, project)
	input := exporting.OperationInput{Kind: "clip_merge", Body: json.RawMessage(`{"expectedRevision":1,"requestId":"merge-native-once","clipIds":["a","b"],"name":"合并"}`)}
	task, err := c.CreateOperation(ctx, "owner", project, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" || task.OutputAssetID == nil {
		t.Fatalf("merge: %+v %v", task, err)
	}
	original, err := s.originals.(*assets.Store).Describe(ctx, "owner", *task.OutputAssetID)
	if err != nil || original.MIMEType != "video/quicktime" {
		t.Fatal(original, err)
	}
	replay, err := c.CreateOperation(ctx, "owner", project, input, fresh)
	if err != nil || replay.ID != task.ID {
		t.Fatal("idempotence", replay, err)
	}
	service := timelinecase.Service{Repository: s.Projects, Media: s.Projects, Merges: s.Projects}
	batch, err := document.DecodeBatch(json.RawMessage(`{"expectedRevision":1,"requestId":"apply-merge-once","operations":[{"type":"applyClipMerge","taskId":"` + task.ID + `","newClipId":"merged"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, err := service.Execute(ctx, "owner", project, batch, fresh)
	if err != nil {
		t.Fatal(err)
	}
	// Operations on one task share its source receipt for the whole batch.
	// An edit after undo must not silently become part of that receipt.
	stale, err := document.DecodeBatch(json.RawMessage(`{"expectedRevision":2,"requestId":"reject-stale-merge","operations":[
		{"type":"undoClipMerge","taskId":"` + task.ID + `","newClipId":"merged"},
		{"type":"updateClip","clipId":"a","patch":{"name":"edited"}},
		{"type":"applyClipMerge","taskId":"` + task.ID + `","newClipId":"merged"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	var problem *fault.Error
	if _, err := service.Execute(ctx, "owner", project, stale, fresh); !errors.As(err, &problem) || problem.Status != 422 || problem.Code != "merge_source_changed" {
		t.Fatalf("stale merge should not replace the edit: %v", err)
	}
	if seen, err := s.Projects.ReplayTimeline(ctx, "owner", project, stale); err != nil || seen {
		t.Fatal("unexpected receipt for rejected merge", seen, err)
	}
	current, err := s.Projects.Timeline(ctx, "owner", project)
	if err != nil || current.Revision != applied.Revision || !bytes.Equal(current.Document, applied.Document) {
		t.Fatal("rejected batch changed the timeline", err)
	}
	undo, err := document.DecodeBatch(json.RawMessage(`{"expectedRevision":2,"requestId":"undo-merge-once","operations":[{"type":"undoClipMerge","taskId":"` + task.ID + `","newClipId":"merged"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.Execute(ctx, "owner", project, undo, fresh)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := document.Normalize(restored.Document)
	if err != nil {
		t.Fatal(err)
	}
	start, _ := doc.MergeSelection([]string{"a", "b"})
	before, _ := normalized.MergeSelection([]string{"a", "b"})
	x, _ := json.Marshal(start)
	y, _ := json.Marshal(before)
	if string(x) != string(y) {
		t.Fatal("undo changed source")
	}
	s.db.Exec(`UPDATE video_editor_asset_metadata SET revision=revision+1 WHERE asset_id=?`, published.ID)
	batch.Expected = restored.Revision
	batch.Request = "changed-merge-once"
	if _, err = service.Execute(ctx, "owner", project, batch, fresh); err == nil {
		t.Fatal("changed source merge applied")
	}
}
func seedNativeVideoTimeline(t *testing.T, s *VideoExportStore, c *exporting.Controller, project string) (document.Document, exporting.PublishedFile) {
	t.Helper()
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	originalRequest := exporting.Request{Document: json.RawMessage(`{"tracks":[{"id":"visual","name":"v","kind":"visual","order":0,"clips":[{"id":"color","trackId":"visual","kind":"color","name":"c","timelineStartUs":0,"durationUs":600000,"color":"#00ff00"}]}]}`), Preset: "720p30", StartUS: 0, EndUS: 600000, Filename: "source.mp4", Files: []exporting.Input{}}
	output, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	output.Chmod(0600)
	defer output.Close()
	engine := c.Engine.(*countedVideoRenderer).renderer
	rendered, err := engine.Render(ctx, "owner", project, originalRequest, output)
	if err != nil {
		t.Fatal(err)
	}
	scope := exporting.StageRequest{Owner: "owner", Project: project, RequestID: "11223344556677889900112233445566", Filename: "source.mp4", MIME: "video/mp4", SHA256: rendered.SHA256, ByteSize: rendered.ByteSize}
	published, err := c.Publisher.Publish(ctx, scope, output, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'ready',?,?,'{}',0,?,?)`, published.ID, project, string(rendered.Probe), rendered.SHA256, stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"tracks": []any{map[string]any{"id": "visual", "name": "Visual", "kind": "visual", "order": 0, "clips": []any{
		map[string]any{"id": "a", "trackId": "visual", "kind": "video", "name": "A", "timelineStartUs": 0, "durationUs": 200000, "assetId": published.ID},
		map[string]any{"id": "b", "trackId": "visual", "kind": "video", "name": "B", "timelineStartUs": 200000, "durationUs": 200000, "sourceInUs": 200000, "assetId": published.ID},
	}}}})
	normalized, err := document.Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = normalized.JSON()
	if _, err = s.db.Exec(`UPDATE video_editor_timelines SET document=?,revision=1 WHERE project_id=?`, string(raw), project); err != nil {
		t.Fatal(err)
	}

	return normalized, published
}
