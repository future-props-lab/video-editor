package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

func TestActualImageBakeKeepsOriginalAndPublishesTransparentPNG(t *testing.T) {
	s, c, _, _, project, _ := controllerFixture(t, true)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	im := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			col := color.NRGBA{G: 255, A: 255}
			if x < 32 {
				col = color.NRGBA{R: 255, A: 255}
			}
			im.SetNRGBA(x, y, col)
		}
	}
	buffer := new(bytes.Buffer)
	png.Encode(buffer, im)
	sum := sha256.Sum256(buffer.Bytes())
	input, err := os.CreateTemp(t.TempDir(), "image")
	if err != nil {
		t.Fatal(err)
	}
	input.Chmod(0600)
	input.Write(buffer.Bytes())
	input.Seek(0, 0)
	defer input.Close()
	scope := exporting.StageRequest{Owner: "owner", Project: project, RequestID: "aabbccddeeff11223344556677889900", Filename: "green.png", MIME: "image/png", SHA256: hex.EncodeToString(sum[:]), ByteSize: int64(buffer.Len())}
	original, err := c.Publisher.Publish(ctx, scope, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES(?,?,'ready','{"durationUs":5000000}',?,'{}',0,?,?)`, original.ID, project, scope.SHA256, stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"expectedRevision":0,"requestId":"image-bake-once","effects":{"chromaKey":{"enabled":true,"color":"#00ff00","similarity":10,"smoothness":0,"despill":0}}}`)
	task, err := c.CreateOperation(ctx, "owner", project, exporting.OperationInput{Kind: "asset_bake", AssetID: original.ID, Body: body}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	waitVideoExportIdle(t, c)
	task, err = s.ExportTask(ctx, "owner", project, task.ID)
	if err != nil || task.Status != "completed" || task.OutputAssetID == nil {
		t.Fatal(task, err)
	}
	file, record, err := s.originals.Content(ctx, "owner", *task.OutputAssetID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if record.Kind != "image" || record.MIMEType != "image/png" {
		t.Fatal(record)
	}
	baked, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, alpha := baked.At(48, 16).RGBA()
	red, _, _, leftAlpha := baked.At(16, 16).RGBA()
	if alpha != 0 || red < 60000 || leftAlpha != 65535 {
		t.Fatal("chroma pixels incorrect", alpha, red, leftAlpha)
	}
	source, err := s.originals.(*assets.Store).Describe(ctx, "owner", original.ID)
	if err != nil || source.ByteSize != scope.ByteSize {
		t.Fatal("source changed", err)
	}
	var detail map[string]any
	if json.Unmarshal(task.Detail, &detail) != nil || detail["effects"] == nil {
		t.Fatal("bake effects receipt missing")
	}
	before, err := s.Timeline(ctx, "owner", project)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PlaceBakeOutput(ctx, "owner", project, task.ID, *task.OutputAssetID, fresh); err != nil {
		t.Fatal(err)
	}
	placed, err := s.Timeline(ctx, "owner", project)
	if err != nil || placed.Revision != before.Revision+1 {
		t.Fatal(placed, err)
	}
	var value map[string]any
	json.Unmarshal(placed.Document, &value)
	organization := value["assetOrganization"].(map[string]any)
	ids := organization["rootAssetIds"].([]any)
	if len(ids) != 2 || ids[0] != original.ID || ids[1] != *task.OutputAssetID {
		t.Fatal("bake organization parity", ids)
	}
	if err = s.PlaceBakeOutput(ctx, "owner", project, task.ID, *task.OutputAssetID, fresh); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Timeline(ctx, "owner", project)
	if again.Revision != placed.Revision {
		t.Fatal("repeated placement changed timeline")
	}
	if err = c.RecoverObserved(ctx); err != nil {
		t.Fatal("image recovery", err)
	}
}
