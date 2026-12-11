// Package projectassets owns local media derivation for Video projects.
package projectassets

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// FrameRequest is the published extraction body. Only stored project originals
// are read; the caller supplies positions, never a path or URL.
type FrameRequest struct {
	PositionsMS []int64 `json:"positions_ms"`
	MaxWidth    int     `json:"max_width"`
	Output      string  `json:"output"`
}

const (
	maxFramePositions = 25
	maxFramePosition  = 86_400_000
	minFrameWidth     = 64
	maxFrameWidth     = 1920
	maxFrameSource    = 512 << 20
	maxFrameOutput    = 32 << 20
	maxFramesTotal    = 256 << 20
	frameToolTimeout  = 60 * time.Second
)

type FrameSources interface {
	Content(context.Context, string, string) (*os.File, assets.Asset, error)
}

// FrameExtractor reads a frozen original into a private workspace and runs the
// configured ffmpeg tool without a shell. It never publishes an asset.
type FrameExtractor struct {
	Sources       FrameSources
	ToolDirectory string
	Staging       string
	slots         chan struct{}
	run           func(context.Context, string, string, []int64, int) ([]string, error)
}

func NewFrameExtractor(toolDirectory, staging string, sources FrameSources) *FrameExtractor {
	e := &FrameExtractor{Sources: sources, ToolDirectory: toolDirectory, Staging: staging, slots: make(chan struct{}, 2)}
	e.run = e.extract
	return e
}

func framesEngineUnavailable() error {
	return fault.New(503, "video_frame_engine_unavailable", "视频帧提取引擎尚未配置或不可用")
}

// Extract returns the encoded archive, its MIME type and the download name.
func (e *FrameExtractor) Extract(ctx context.Context, owner, assetID string, body FrameRequest) ([]byte, string, string, error) {
	if err := normalizeFrameRequest(&body); err != nil {
		return nil, "", "", err
	}
	if e == nil || e.Sources == nil || !filepath.IsAbs(e.ToolDirectory) {
		return nil, "", "", framesEngineUnavailable()
	}
	if _, err := privatefile.CheckRoot(e.Staging); err != nil {
		return nil, "", "", framesEngineUnavailable()
	}
	source, record, err := e.Sources.Content(ctx, owner, assetID)
	if err != nil {
		return nil, "", "", err
	}
	defer source.Close()
	if record.OwnerID != owner {
		return nil, "", "", fault.New(404, "not_found", "文件不存在")
	}
	if record.Kind != "video" {
		return nil, "", "", fault.New(422, "video_frames_requires_video", "逐帧提取只支持视频文件")
	}
	if record.ByteSize <= 0 || record.ByteSize > maxFrameSource {
		return nil, "", "", fault.New(413, "video_frames_too_large", "视频原件超过逐帧提取限制")
	}
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		return nil, "", "", ctx.Err()
	}
	workspace, err := os.MkdirTemp(e.Staging, "frames-")
	if err != nil {
		return nil, "", "", framesEngineUnavailable()
	}
	defer os.RemoveAll(workspace)
	input := filepath.Join(workspace, "source")
	if err := freezeFrameSource(ctx, source, record.ByteSize, input); err != nil {
		return nil, "", "", err
	}
	width := body.MaxWidth
	paths, err := e.run(ctx, input, workspace, body.PositionsMS, width)
	if err != nil {
		return nil, "", "", err
	}
	if len(paths) != len(body.PositionsMS) {
		return nil, "", "", fault.New(422, "video_frames_failed", "视频帧提取结果不完整")
	}
	if body.Output == "grid" {
		grid, err := e.grid(ctx, workspace, paths)
		if err != nil {
			return nil, "", "", err
		}
		return grid, "image/png", "frames.png", nil
	}
	archive, err := frameZip(paths)
	if err != nil {
		return nil, "", "", err
	}
	return archive, "application/zip", "frames.zip", nil
}

func normalizeFrameRequest(body *FrameRequest) error {
	if len(body.PositionsMS) < 1 || len(body.PositionsMS) > maxFramePositions {
		return fault.New(422, "invalid_video_frames", "逐帧提取需要 1 至 25 个时间点")
	}
	for _, position := range body.PositionsMS {
		if position < 0 || position > maxFramePosition {
			return fault.New(422, "invalid_video_frames", "逐帧提取时间点无效")
		}
	}
	if body.MaxWidth == 0 {
		body.MaxWidth = 1280
	}
	if body.MaxWidth < minFrameWidth || body.MaxWidth > maxFrameWidth {
		return fault.New(422, "invalid_video_frames", "逐帧提取宽度无效")
	}
	if body.Output == "" {
		body.Output = "zip"
	}
	if body.Output != "zip" && body.Output != "grid" {
		return fault.New(422, "invalid_video_frames", "逐帧提取输出类型无效")
	}
	if body.Output == "grid" && len(body.PositionsMS) != 4 && len(body.PositionsMS) != 9 {
		return fault.New(422, "invalid_video_frames", "宫格输出需要 4 或 9 帧")
	}
	return nil
}

// freezeFrameSource copies exactly the described original into the workspace
// and rejects a file that changed while it was being read.
func freezeFrameSource(ctx context.Context, source *os.File, size int64, target string) error {
	before, err := source.Stat()
	if err != nil || before.Size() != size {
		return fault.New(409, "source_changed", "视频原件已变化，请重新核对")
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(output, io.LimitReader(contextReader{ctx, source}, size+1))
	closeErr := output.Close()
	after, statErr := source.Stat()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if copyErr != nil || closeErr != nil || statErr != nil || written != size || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fault.New(409, "source_changed", "视频原件已变化，请重新核对")
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(body []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(body)
}

func (e *FrameExtractor) extract(ctx context.Context, source, directory string, positions []int64, width int) ([]string, error) {
	ffmpeg := filepath.Join(e.ToolDirectory, "ffmpeg")
	out := make([]string, len(positions))
	for index, position := range positions {
		target := filepath.Join(directory, fmt.Sprintf("frame-%02d-%dms.png", index+1, position))
		args := []string{
			"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
			"-ss", strconv.FormatFloat(float64(position)/1000, 'f', 3, 64),
			"-protocol_whitelist", "file,pipe",
			"-i", source,
			"-frames:v", "1",
			"-vf", fmt.Sprintf("scale='min(%d,iw)':-1", width),
			target,
		}
		result, err := process.Run(ctx, process.Options{Executable: ffmpeg, Args: args, Dir: directory, MaxStdout: 0, Timeout: frameToolTimeout})
		if err != nil || result.ExitCode != 0 {
			return nil, fault.New(422, "video_frames_failed", "视频帧位置超出范围或视频无法解码")
		}
		if err := validateFramePNG(target, width); err != nil {
			return nil, err
		}
		out[index] = target
	}
	return out, nil
}

func validateFramePNG(path string, width int) error {
	file, err := os.Open(path)
	if err != nil {
		return fault.New(422, "video_frames_failed", "视频帧提取没有返回图片")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 8 || info.Size() > maxFrameOutput {
		return fault.New(422, "video_frames_failed", "视频帧提取结果无效")
	}
	config, format, err := image.DecodeConfig(io.LimitReader(file, 1<<20))
	if err != nil || format != "png" || config.Width < 1 || config.Height < 1 || config.Width > width {
		return fault.New(422, "video_frames_failed", "视频帧提取结果无效")
	}
	return nil
}

func (e *FrameExtractor) grid(ctx context.Context, directory string, paths []string) ([]byte, error) {
	columns := 2
	if len(paths) == 9 {
		columns = 3
	}
	for index, path := range paths {
		sequence := filepath.Join(directory, fmt.Sprintf("grid-%02d.png", index+1))
		if err := linkOrCopy(path, sequence); err != nil {
			return nil, err
		}
	}
	target := filepath.Join(directory, "frames.png")
	ffmpeg := filepath.Join(e.ToolDirectory, "ffmpeg")
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-i", filepath.Join(directory, "grid-%02d.png"),
		"-vf", fmt.Sprintf("tile=%dx%d", columns, columns),
		"-frames:v", "1",
		target,
	}
	result, err := process.Run(ctx, process.Options{Executable: ffmpeg, Args: args, Dir: directory, MaxStdout: 0, Timeout: frameToolTimeout})
	if err != nil || result.ExitCode != 0 {
		return nil, fault.New(422, "video_frames_failed", "宫格合成未能完成")
	}
	data, err := readBounded(target, maxFramesTotal)
	if err != nil {
		return nil, fault.New(422, "video_frames_failed", "宫格合成结果无效")
	}
	return data, nil
}

func linkOrCopy(source, target string) error {
	if err := os.Link(source, target); err == nil {
		return nil
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func frameZip(paths []string) ([]byte, error) {
	var total int64
	buffer := &bytes.Buffer{}
	archive := zip.NewWriter(buffer)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || info.Size() > maxFrameOutput {
			return nil, fault.New(422, "video_frames_failed", "视频帧提取结果无效")
		}
		total += info.Size()
		if total > maxFramesTotal {
			return nil, fault.New(413, "video_frames_too_large", "视频帧提取结果超过大小限制")
		}
		entry, err := archive.Create(filepath.Base(path))
		if err != nil {
			return nil, err
		}
		input, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		_, copyErr := io.Copy(entry, input)
		input.Close()
		if copyErr != nil {
			return nil, copyErr
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if int64(buffer.Len()) > maxFramesTotal {
		return nil, fault.New(413, "video_frames_too_large", "视频帧提取结果超过大小限制")
	}
	return buffer.Bytes(), nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() < 1 || info.Size() > limit {
		return nil, fmt.Errorf("unexpected frame output")
	}
	return io.ReadAll(io.LimitReader(file, limit))
}
