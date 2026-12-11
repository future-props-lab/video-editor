// Package compositor adapts a credential-free Python rendering closure. Go
// retains project/owner checks, original leases, bounds and process lifetime.
package compositor

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/future-props-lab/video-editor/internal/document"
)

type Originals interface {
	Content(context.Context, string, string) (*os.File, assets.Asset, error)
}
type Engine struct {
	Python, Script, Staging, ToolDirectory string
	Originals                              Originals
	slots                                  chan struct{}
	waiters                                chan struct{}
}

func New(python, script, staging, tools string, originals Originals) *Engine {
	return &Engine{Python: python, Script: script, Staging: staging, ToolDirectory: tools, Originals: originals, slots: make(chan struct{}, 2), waiters: make(chan struct{}, 16)}
}

type reader struct {
	ctx   context.Context
	input io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}
func unavailable() error {
	return fault.New(503, "video_frame_engine_unavailable", "精确画面合成引擎尚未配置或不可用")
}

func (e *Engine) Frame(ctx context.Context, owner, project string, doc document.Document, timeUS int64, width int, compare string) ([]byte, error) {
	if err := doc.CheckFrame(timeUS, width, compare); err != nil {
		return nil, err
	}
	input, err := e.run(ctx, owner, project, doc.FrameAssets(timeUS), map[string]any{"operation": "frame", "document": doc.Value, "time_us": timeUS, "width": width, "without_chroma_clip_id": compare}, 45*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeImage(input, width, width*9/16)
}

// run shares the same owner-bound FD staging, queue and isolated process for
// deterministic frame, text-layer and audio analysis operations.
func (e *Engine) run(ctx context.Context, owner, project string, ids []string, body map[string]any, timeout time.Duration) ([]byte, error) {
	if e == nil || !filepath.IsAbs(e.Python) || !filepath.IsAbs(e.Script) || e.Originals == nil {
		return nil, unavailable()
	}
	if _, err := privatefile.CheckRoot(e.Staging); err != nil {
		return nil, unavailable()
	}
	release, err := e.acquireFrame(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	root, err := os.MkdirTemp(e.Staging, "frame-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	files := map[string]string{}
	var total int64
	for index, id := range ids {
		file, record, err := e.Originals.Content(ctx, owner, id)
		if err != nil {
			return nil, err
		}
		if record.OwnerID != owner || !record.VideoProjectID.Valid || record.VideoProjectID.String != project || record.ProjectID.Valid || record.GalgameProjectID.Valid || record.MotionProjectID.Valid {
			file.Close()
			return nil, fault.New(404, "not_found", "预览素材不属于当前项目")
		}
		if record.ByteSize < 0 || record.ByteSize > 512<<20 || total > (512<<20)-record.ByteSize {
			file.Close()
			return nil, fault.New(413, "preview_too_large", "当前预览原件总量过大")
		}
		total += record.ByteSize
		name := "input-" + strconv.Itoa(index)
		target, err := os.OpenFile(filepath.Join(root, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			file.Close()
			return nil, err
		}
		before, err := file.Stat()
		if err != nil {
			file.Close()
			target.Close()
			return nil, err
		}
		n, copyErr := io.Copy(target, io.LimitReader(reader{ctx, file}, record.ByteSize+1))
		after, statErr := file.Stat()
		closeErr := target.Close()
		file.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if copyErr != nil || closeErr != nil || statErr != nil || n != record.ByteSize || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			return nil, fault.New(409, "source_changed", "预览原件已变化，请重新核对")
		}
		files[id] = name
	}
	body["schema_version"], body["assets"] = 1, files
	input, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if len(input) > 8<<20 {
		return nil, fault.New(413, "preview_too_large", "预览文档过大")
	}
	env := []string{"PATH=/usr/bin:/bin", "LANG=en_US.UTF-8"}
	if filepath.IsAbs(e.ToolDirectory) {
		env[0] = "PATH=" + e.ToolDirectory + ":/usr/bin:/bin"
	}
	result, err := process.Run(ctx, process.Options{Executable: e.Python, Args: []string{"-I", "-B", e.Script}, Dir: root, Env: env, Input: bytes.NewReader(input), MaxStdout: 18 << 20, Timeout: timeout})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fault.New(503, "video_frame_failed", "精确画面合成未能完成")
	}
	return result.Output, nil
}

func decodeImage(input []byte, width, height int) ([]byte, error) {
	var reply struct {
		Schema  int    `json:"schema_version"`
		Content []byte `json:"content"`
		Error   *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(input, &reply) != nil || reply.Schema != 1 {
		return nil, unavailable()
	}
	if reply.Error != nil {
		if reply.Error.Code == "frame_rejected" {
			return nil, fault.New(422, "invalid_frame", "预览输入或原件不能完成合成")
		}
		return nil, fault.New(503, "video_frame_failed", "精确画面合成未能完成")
	}
	if len(reply.Content) < 8 || len(reply.Content) > 12<<20 {
		return nil, unavailable()
	}
	config, err := png.DecodeConfig(bytes.NewReader(reply.Content))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 16384 || config.Height > 16384 || int64(config.Width)*int64(config.Height) > 32_000_000 || width > 0 && (config.Width != width || config.Height != height) {
		return nil, unavailable()
	}
	return reply.Content, nil
}
