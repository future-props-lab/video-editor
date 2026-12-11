package projectassets

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type frameTestSources struct {
	file   *os.File
	record assets.Asset
	err    error
}

func (s frameTestSources) Content(context.Context, string, string) (*os.File, assets.Asset, error) {
	return s.file, s.record, s.err
}

func frameFixture(t *testing.T, kind string, positions int) (*FrameExtractor, *bytes.Buffer) {
	t.Helper()
	staging, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(staging, 0700); err != nil {
		t.Fatal(err)
	}
	source, err := os.CreateTemp(t.TempDir(), "source-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.Close() })
	if _, err := source.Write([]byte("video-bytes")); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	captured := &bytes.Buffer{}
	extractor := NewFrameExtractor("/configured/tools", staging, frameTestSources{file: source, record: assets.Asset{OwnerID: "owner", Kind: kind, ByteSize: int64(len("video-bytes"))}})
	extractor.run = func(_ context.Context, _ string, directory string, positions []int64, width int) ([]string, error) {
		captured.WriteString(filepath.Base(directory))
		out := make([]string, len(positions))
		for index, position := range positions {
			target := filepath.Join(directory, fmt.Sprintf("frame-%02d-%dms.png", index+1, position))
			if err := writeTestPNG(target, width); err != nil {
				return nil, err
			}
			out[index] = target
		}
		return out, nil
	}
	return extractor, captured
}

func writeTestPNG(path string, width int) error {
	value := image.NewNRGBA(image.Rect(0, 0, width, width/2))
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return png.Encode(file, value)
}

func TestExtractVideoFramesZip(t *testing.T) {
	extractor, _ := frameFixture(t, "video", 0)
	data, contentType, name, err := extractor.Extract(context.Background(), "owner", "asset", FrameRequest{PositionsMS: []int64{0, 1000}, MaxWidth: 128, Output: "zip"})
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "application/zip" || name != "frames.zip" {
		t.Fatal(contentType, name)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) != 2 {
		t.Fatal("zip", err, len(archive.File))
	}
	if archive.File[0].Name != "frame-01-0ms.png" || archive.File[1].Name != "frame-02-1000ms.png" {
		t.Fatal(archive.File[0].Name, archive.File[1].Name)
	}
}

func TestExtractVideoFramesRejectsInvalidRequest(t *testing.T) {
	extractor, _ := frameFixture(t, "video", 0)
	for _, body := range []FrameRequest{
		{PositionsMS: nil},
		{PositionsMS: []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25}},
		{PositionsMS: []int64{-1}},
		{PositionsMS: []int64{86_400_001}},
		{PositionsMS: []int64{0}, MaxWidth: 63},
		{PositionsMS: []int64{0}, MaxWidth: 1921},
		{PositionsMS: []int64{0}, Output: "gif"},
	} {
		if _, _, _, err := extractor.Extract(context.Background(), "owner", "asset", body); err == nil {
			t.Fatalf("accepted %+v", body)
		}
	}
	var problem *fault.Error
	if _, _, _, err := extractor.Extract(context.Background(), "owner", "asset", FrameRequest{PositionsMS: []int64{0, 1, 2}, Output: "grid"}); !errors.As(err, &problem) || problem.Code != "invalid_video_frames" {
		t.Fatal(err)
	}
}

func TestExtractVideoFramesRequiresVideoAndOwnedAsset(t *testing.T) {
	extractor, _ := frameFixture(t, "image", 0)
	var problem *fault.Error
	_, _, _, err := extractor.Extract(context.Background(), "owner", "asset", FrameRequest{PositionsMS: []int64{0}})
	if !errors.As(err, &problem) || problem.Code != "video_frames_requires_video" {
		t.Fatal(err)
	}
	source := &frameTestSources{err: fault.New(404, "not_found", "文件不存在")}
	staging, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(staging, 0700)
	extractor = NewFrameExtractor("/configured/tools", staging, source)
	_, _, _, err = extractor.Extract(context.Background(), "owner", "missing", FrameRequest{PositionsMS: []int64{0}})
	if !errors.As(err, &problem) || problem.Status != 404 {
		t.Fatal(err)
	}
}

func TestExtractVideoFramesFailsWithoutEngine(t *testing.T) {
	source, err := os.CreateTemp(t.TempDir(), "source-")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	extractor := NewFrameExtractor("", t.TempDir(), frameTestSources{file: source, record: assets.Asset{OwnerID: "owner", Kind: "video", ByteSize: 1}})
	_, _, _, err = extractor.Extract(context.Background(), "owner", "asset", FrameRequest{PositionsMS: []int64{0}})
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Code != "video_frame_engine_unavailable" {
		t.Fatal(err)
	}
}
