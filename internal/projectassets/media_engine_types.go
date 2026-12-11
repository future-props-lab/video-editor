package projectassets

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type MediaDescriptor struct {
	AssetID, Filename, MIME, Kind, SHA256 string
	ByteSize                              int64
}
type DerivedFile struct {
	Filename  string `json:"filename"`
	MIME      string `json:"mime"`
	SHA256    string `json:"sha256"`
	ByteSize  int64  `json:"byte_size"`
	Partial   bool   `json:"partial,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}
type MediaResult struct {
	RetainedArtifact     string                 `json:"retained_artifact,omitempty"`
	ExecutionUnconfirmed bool                   `json:"execution_unconfirmed,omitempty"`
	Probe                json.RawMessage        `json:"probe"`
	Fingerprint          string                 `json:"fingerprint"`
	Variants             map[string]DerivedFile `json:"variants"`
}
type MediaConfig struct {
	Python, Script, Staging, ToolDirectory string
	MaxInputBytes, MaxOutputBytes          int64
	Timeout                                time.Duration
}
type MediaEngine struct {
	config MediaConfig
	slots  chan struct{}
}

func NewMediaEngine(config MediaConfig) *MediaEngine {
	return &MediaEngine{config: config, slots: make(chan struct{}, 1)}
}

var mediaHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

func mediaUnavailable() error {
	return fault.New(503, "video_media_engine_unavailable", "本地素材处理引擎尚未配置或不可用")
}
func mediaInvalid(detail string) error { return fault.New(422, "invalid_video_media", detail) }
func (e *MediaEngine) limits() (int64, int64, time.Duration) {
	input, output, timeout := e.config.MaxInputBytes, e.config.MaxOutputBytes, e.config.Timeout
	if input <= 0 {
		input = 200 << 20
	}
	if output <= 0 {
		output = 512 << 20
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return input, output, timeout
}
func (e *MediaEngine) Ready() error {
	if e == nil || !filepath.IsAbs(e.config.Python) || !filepath.IsAbs(e.config.Script) || !filepath.IsAbs(e.config.ToolDirectory) {
		return mediaUnavailable()
	}
	if _, err := privatefile.CheckRoot(e.config.Staging); err != nil {
		return mediaUnavailable()
	}
	for _, path := range []string{e.config.Python, filepath.Join(e.config.ToolDirectory, "ffmpeg"), filepath.Join(e.config.ToolDirectory, "ffprobe")} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return mediaUnavailable()
		}
	}
	info, err := os.Lstat(e.config.Script)
	if err != nil || !info.Mode().IsRegular() {
		return mediaUnavailable()
	}
	_, output, _ := e.limits()
	if output > 2<<30 {
		return mediaInvalid("素材派生容量超过执行边界")
	}
	return nil
}

type mediaContextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r mediaContextReader) Read(body []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(body)
}

// MediaExecutionUnknown takes precedence over a cancelled context: an owned
// process group that was not confirmed reaped cannot become a cancellation
// receipt or release its task's input protection.
type MediaExecutionUnknown struct{ Cause error }

func (e *MediaExecutionUnknown) Error() string {
	return "素材执行、观察或进程回收未确认，原件与任务保留供核对"
}
func (e *MediaExecutionUnknown) Unwrap() error { return e.Cause }

func PreserveMediaUncertainty(cause error) error { return &MediaExecutionUnknown{Cause: cause} }
func MediaUnconfirmed(err error) bool {
	var unknown *MediaExecutionUnknown
	return errors.As(err, &unknown) || errors.Is(err, process.ErrDuplexCleanup)
}
