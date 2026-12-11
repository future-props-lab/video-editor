package exporting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
type Config struct {
	Python, Script, Staging, ToolDirectory string
	MaxDurationUS, MaxOutputBytes          int64
	Timeout                                time.Duration
}
type Engine struct {
	config    Config
	originals Originals
	slots     chan struct{}
}

func NewEngine(config Config, originals Originals) *Engine {
	return &Engine{config: config, originals: originals, slots: make(chan struct{}, 1)}
}

type Output struct {
	SHA256    string          `json:"sha256"`
	ByteSize  int64           `json:"byte_size"`
	Probe     json.RawMessage `json:"probe"`
	Partial   bool            `json:"partial,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

func engineUnavailable() error {
	return fault.New(503, "video_export_engine_unavailable", "本地成片导出引擎未配置或不可用")
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p)
}

// Render writes a completely verified movie to a caller-owned empty private
// file. The caller owns its persistence/publication and must retain unknown
// publication outcomes. Staging is removed only after owned process cleanup
// and preservation of all observed output have both been confirmed.
// No user path or output destination is passed to the Python engine.
func (e *Engine) Render(ctx context.Context, owner, projectID string, request Request, destination *os.File) (out Output, err error) {
	if err = request.Validate(); err != nil {
		return out, err
	}
	preset, ok := Presets[request.Preset]
	if !ok {
		return out, invalid("导出规格无效")
	}
	doc, err := document.Normalize(request.Document)
	if err != nil {
		return out, err
	}
	duration, err := doc.Duration()
	if err != nil {
		return out, err
	}
	if request.EndUS > duration {
		return out, invalid("导出范围超出时间轴")
	}
	if err = e.Ready(); err != nil {
		return out, err
	}
	maximumDuration := e.config.MaxDurationUS
	if maximumDuration <= 0 {
		maximumDuration = 30 * 60 * 1_000_000
	}
	if request.EndUS-request.StartUS > maximumDuration {
		return out, fault.New(413, "export_capacity_exceeded", "导出时长超过当前本地执行容量")
	}
	if destination == nil {
		return out, invalid("导出目标必须为本次私有空文件")
	}
	info, err := destination.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 || info.Mode().Perm()&0077 != 0 {
		return out, invalid("导出目标必须为本次私有空文件")
	}
	ids := doc.AssetIDs()
	if len(request.Segments) > 0 {
		ids = []string{}
		for _, f := range request.Files {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) != len(request.Files) {
		return out, invalid("导出原件闭包不匹配")
	}
	for i, id := range ids {
		if request.Files[i].ID != id {
			return out, invalid("导出原件闭包不匹配")
		}
	}
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	default:
		return out, fault.New(429, "export_busy", "本地导出繁忙，请稍后重试")
	}
	root, err := os.MkdirTemp(e.config.Staging, "export-")
	if err != nil {
		return out, err
	}
	var confirmed *Output
	defer func() {
		// A process group may still be writing. Do not copy changing output or
		// unlink its sole workspace until owned cleanup has been confirmed.
		if engineUnconfirmed(err) {
			err = PreserveEngineUncertainty(err)
			return
		}
		if err != nil {
			captureCtx, captureCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			maximum := e.config.MaxOutputBytes
			if maximum <= 0 {
				maximum = 2 << 30
			}
			retained, captureErr := capturePrivateExportNamed(captureCtx, e.config.Staging, filepath.Base(root), exportOutputName(request), destination, maximum)
			captureCancel()
			if retained.ByteSize > 0 {
				out = retained
				if confirmed != nil && !retained.Truncated && confirmed.ByteSize == retained.ByteSize && confirmed.SHA256 == retained.SHA256 {
					out = *confirmed
				}
			}
			if captureErr != nil {
				err = PreserveEngineUncertainty(errors.Join(err, captureErr))
				return // The private workspace may contain the only observed bytes.
			}
			if retained.Truncated {
				err = PreserveEngineUncertainty(err)
				return // Preserve the complete oversized original as well as its preview.
			}
		}
		if cleanupErr := os.RemoveAll(root); cleanupErr != nil {
			err = PreserveEngineUncertainty(errors.Join(err, fault.New(503, "export_cleanup_unconfirmed", "导出临时目录清理未确认")))
		}
	}()
	encodedRequest, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	requestHash := sha256.Sum256(encodedRequest)
	ownerHash := sha256.Sum256([]byte(owner))
	projectHash := sha256.Sum256([]byte(projectID))
	if err = privatefile.JSON(filepath.Join(root, "go-export-evidence.json"), struct {
		Version int    `json:"version"`
		Request string `json:"request_sha256"`
		Owner   string `json:"owner_sha256"`
		Project string `json:"project_sha256"`
	}{1, hex.EncodeToString(requestHash[:]), hex.EncodeToString(ownerHash[:]), hex.EncodeToString(projectHash[:])}); err != nil {
		return out, err
	}
	staged := map[string]string{}
	var total int64
	for i, input := range request.Files {
		name := "input-" + strconv.Itoa(i)
		target, openErr := os.OpenFile(filepath.Join(root, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			return out, openErr
		}
		record, copyErr := CopyOriginal(ctx, e.originals, owner, projectID, input, target, MaxInputBytes-total)
		closeErr := target.Close()
		if copyErr != nil {
			return out, copyErr
		}
		if closeErr != nil {
			return out, closeErr
		}
		total += record.ByteSize
		staged[input.ID] = name
	}

	raw, err := json.Marshal(map[string]any{"schema_version": 1, "operation": "export", "document": request.Document, "preset": request.Preset, "start_us": request.StartUS, "end_us": request.EndUS, "assets": staged, "transparent": request.Transparent, "image_bake": request.ImageBake, "segments": request.Segments})
	if err != nil {
		return out, err
	}
	timeout := e.config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	session, err := process.StartDuplex(runCtx, process.DuplexOptions{Executable: e.config.Python, Args: []string{"-I", "-B", e.config.Script}, Dir: root, Env: []string{"PATH=" + e.config.ToolDirectory + ":/usr/bin:/bin", "LANG=en_US.UTF-8", "FPL_VIDEO_TOOL_DIRECTORY=" + e.config.ToolDirectory}, GracePeriod: 250 * time.Millisecond})
	if err != nil {
		return out, engineUnavailable()
	}
	defer func() {
		if cleanupErr := session.Close(); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	if _, err = session.Stdin().Write(raw); err != nil {
		if runCtx.Err() != nil {
			return out, runCtx.Err()
		}
		return out, err
	}
	if err = session.Stdin().Close(); err != nil {
		return out, err
	}
	response, readErr := io.ReadAll(io.LimitReader(session.Stdout(), (2<<20)+1))
	if readErr != nil {
		if runCtx.Err() != nil {
			return out, runCtx.Err()
		}
		return out, readErr
	}
	if len(response) > 2<<20 {
		return out, fault.New(503, "video_export_protocol_invalid", "导出结果回执超过限制")
	}
	_, err = session.Wait()
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fault.New(503, "video_export_failed", "本地导出未完成")
	}
	var reply struct {
		Schema int `json:"schema_version"`
		Output
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	decoder := json.NewDecoder(bytes.NewReader(response))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reply) != nil || reply.Schema != 1 {
		return out, engineUnavailable()
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return out, engineUnavailable()
	}
	if reply.Error != nil {
		if reply.Error.Code == "export_rejected" {
			return out, invalid("成片输入或原件不能完成合成")
		}
		return out, fault.New(503, "video_export_failed", "本地导出未完成")
	}
	maximum := e.config.MaxOutputBytes
	if maximum <= 0 {
		maximum = 2 << 30
	}
	if reply.ByteSize <= 0 || reply.ByteSize > maximum || !digestPattern.MatchString(reply.SHA256) {
		return out, fault.New(413, "export_capacity_exceeded", "成片大小或回执无效")
	}
	if len(request.ImageBake) == 0 && len(request.Segments) == 0 {
		if err = verifyVariantProbe(reply.Probe, preset, request.EndUS-request.StartUS, request.Transparent); err != nil {
			return out, err
		}
	}
	outputDirectory, err := privatefile.OpenDirectory(e.config.Staging, filepath.Base(root), false)
	if err != nil {
		return out, err
	}
	defer outputDirectory.Close()
	output, err := outputDirectory.Open(exportOutputName(request), maximum)
	if err != nil {
		return out, err
	}
	defer output.Close()
	actual, err := output.Stat()
	if err != nil || actual.Size() != reply.ByteSize {
		return out, fault.New(409, "export_output_changed", "成片与回执长度不一致")
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, contextReader{ctx, output}); err != nil {
		return out, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != reply.SHA256 {
		return out, fault.New(409, "export_output_changed", "成片摘要不一致")
	}
	if len(request.ImageBake) > 0 {
		if _, err = output.Seek(0, io.SeekStart); err != nil {
			return out, err
		}
		image, e := png.DecodeConfig(output)
		if e != nil || image.Width < 1 || image.Height < 1 || int64(image.Width)*int64(image.Height) > 32_000_000 {
			return out, engineUnavailable()
		}
		var probe struct {
			Kind    string                        `json:"mediaKind"`
			Streams []struct{ Width, Height int } `json:"streams"`
		}
		if json.Unmarshal(reply.Probe, &probe) != nil || probe.Kind != "image" || len(probe.Streams) != 1 || probe.Streams[0].Width != image.Width || probe.Streams[0].Height != image.Height {
			return out, engineUnavailable()
		}
	}
	confirmation := reply.Output
	confirmed = &confirmation
	if _, err = output.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	if latest, checkErr := destination.Stat(); checkErr != nil || latest.Size() != 0 {
		return out, invalid("导出目标在渲染期间已变化")
	}
	if _, err = destination.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	writtenHash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(destination, writtenHash), contextReader{ctx, output})
	if copyErr != nil {
		return out, copyErr
	}
	if written != reply.ByteSize || hex.EncodeToString(writtenHash.Sum(nil)) != reply.SHA256 {
		return out, fault.New(409, "export_output_changed", "写入成片与已确认摘要不一致")
	}
	if err = destination.Sync(); err != nil {
		return out, err
	}
	return reply.Output, nil
}

func exportOutputName(r Request) string {
	if len(r.Segments) > 0 {
		return "output.zip"
	}
	if len(r.ImageBake) > 0 {
		return "output.png"
	}
	if r.Transparent {
		return "output.mov"
	}
	return "output.mp4"
}
