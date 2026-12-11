package storage

import (
	"archive/zip"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeSegmentsPublishOneGroupAndDownloadExactBytesAfterRecovery(t *testing.T) {
	s, c, _, _, project, _ := controllerFixture(t, true)
	seedNativeVideoTimeline(t, s, c, project)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	temporary, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temporary, 0700)
	publication := c.Publisher.Repository.(*VideoPublicationRepository)
	c.Segments = VideoSegmentsPublisher{Repository: publication, Stager: c.Publisher.Stager, Temporary: temporary}
	body := json.RawMessage(`{"expectedRevision":1,"requestId":"segments-native-once","target":null,"segments":[{"clipId":"a","name":"片段A","fps":30,"resolution":"source"},{"clipId":"b","name":"片段B","audioMode":"mute","quality":"small"}]}`)
	task, err := c.CreateOperation(ctx, "owner", project, exporting.OperationInput{Kind: "segment_export", Body: body}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" || task.OutputAssetID != nil {
		t.Fatalf("segments %+v %v", task, err)
	}
	var result struct {
		Segments []struct {
			Asset, Filename string
			Status          string `json:"status"`
		}
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(task.Detail, &raw)
	var output []struct {
		Asset    string `json:"assetId"`
		Filename string `json:"outputFilename"`
		Status   string
	}
	if json.Unmarshal(raw["segments"], &output) != nil || len(output) != 2 {
		t.Fatal(string(task.Detail))
	}
	_ = result
	bundles := SegmentBundles{Projects: s.Projects, Publications: publication, Originals: s.originals.(*assets.Store), Temporary: temporary}
	bundle, err := bundles.Download(ctx, "owner", project, task.ID, fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { bundle.Close(); os.Remove(bundle.Name()) }()
	info, _ := bundle.Stat()
	z, err := zip.NewReader(bundle, info.Size())
	if err != nil || len(z.File) != 2 {
		t.Fatal(err)
	}
	for i, item := range z.File {
		if item.Name != exporting.SegmentMember(i, output[i].Filename) {
			t.Fatal(item.Name)
		}
		reader, _ := item.Open()
		data, _ := io.ReadAll(reader)
		reader.Close()
		original, _, err := s.originals.Content(ctx, "owner", output[i].Asset)
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(original)
		original.Close()
		if hashBytes(data) != hashBytes(content) {
			t.Fatal("download byte mismatch")
		}
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal("segment recovery", err)
	}
	if _, err = bundles.Download(ctx, "foreign", project, task.ID, fresh); err == nil {
		t.Fatal("foreign bundle served")
	}
	again, err := c.CreateOperation(ctx, "owner", project, exporting.OperationInput{Kind: "segment_export", Body: body}, fresh)
	if err != nil || again.ID != task.ID {
		t.Fatal("segment replay duplicated", err)
	}
}
