// Package exporting owns Video's immutable export contract and local execution
// ports. It does not infer authority from an old queued task or a dispatch row.
package exporting

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const MaxRequestBytes = 16 << 20
const MaxInputBytes = int64(8) << 30

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Input struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}
type Request struct {
	Destination  *SegmentDestination `json:"segment_destination,omitempty"`
	PrepareMedia bool                `json:"prepare_media,omitempty"`
	Segments     []Segment           `json:"segments,omitempty"`
	ImageBake    json.RawMessage     `json:"image_bake,omitempty"`
	Document     json.RawMessage     `json:"document"`
	Preset       string              `json:"preset"`
	StartUS      int64               `json:"start_us"`
	EndUS        int64               `json:"end_us"`
	Filename     string              `json:"filename"`
	Transparent  bool                `json:"transparent"`
	VideoBake    bool                `json:"video_bake"`
	Preview      bool                `json:"preview"`
	Files        []Input             `json:"files"`
}

func invalid(message string) error { return fault.New(422, "invalid_video_export", message) }
func (r Request) Validate() error {
	if r.Destination != nil {
		if len(r.Segments) == 0 || r.Destination.Connection == "" {
			return invalid("分段目标绑定无效")
		}
		if err := r.Destination.Target.Validate(); err != nil {
			return err
		}
	}
	if err := r.validateSegments(); err != nil {
		return err
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(r.Document, &document) != nil || document == nil {
		return invalid("导出文档必须为对象")
	}
	if !json.Valid(r.Document) || r.StartUS < 0 || r.EndUS <= r.StartUS || len(r.Files) > 10000 || utf8.RuneCountInString(r.Filename) < 1 || utf8.RuneCountInString(r.Filename) > 255 || filepath.Base(r.Filename) != r.Filename || strings.Contains(r.Filename, `\`) || r.Transparent && r.VideoBake || r.Preview && (r.Transparent || r.VideoBake) {
		return invalid("剪辑导出范围无效")
	}
	suffix := ".mp4"
	if r.Transparent {
		suffix = ".mov"
	}
	if len(r.ImageBake) > 0 {
		suffix = ".png"
		if r.Transparent || r.VideoBake || r.Preview || len(r.Files) != 1 || !json.Valid(r.ImageBake) {
			return invalid("图片烘焙范围无效")
		}
	}
	if !strings.HasSuffix(r.Filename, suffix) {
		return invalid("剪辑导出文件名无效")
	}
	for _, char := range r.Filename {
		if char < 32 {
			return invalid("剪辑导出文件名无效")
		}
	}
	previous := ""
	for _, file := range r.Files {
		if !idPattern.MatchString(file.ID) || !digestPattern.MatchString(file.SHA256) || file.ID <= previous {
			return invalid("剪辑导出原件范围无效")
		}
		previous = file.ID
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > MaxRequestBytes {
		return fault.New(413, "export_snapshot_too_large", "剪辑导出快照过大")
	}
	return nil
}

// Bytes uses the existing Python sorted compact wire format. It is not a claim
// that the caller owns this request or may start its execution.
func (r Request) Bytes() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if r.Files == nil {
		r.Files = []Input{}
	}
	return jsonio.PythonJSONCompact(r)
}

type PreviewInput struct {
	Expected jsonio.Integer64  `json:"expectedRevision"`
	Preset   string            `json:"preset"`
	StartUS  jsonio.Integer64  `json:"startUs"`
	EndUS    *jsonio.Integer64 `json:"endUs"`
}
type CreateInput struct {
	PreviewInput
	RequestID   string `json:"requestId"`
	Fingerprint string `json:"previewFingerprint"`
}

func (in PreviewInput) Validate() error {
	if int64(in.Expected) < 0 || int64(in.StartUS) < 0 || in.EndUS != nil && int64(*in.EndUS) < 1 {
		return invalid("导出预检范围无效")
	}
	if _, ok := Presets[in.Preset]; !ok {
		return invalid("导出规格无效")
	}
	return nil
}
func (in CreateInput) Validate() error {
	if err := in.PreviewInput.Validate(); err != nil {
		return err
	}
	if utf8.RuneCountInString(in.RequestID) < 8 || utf8.RuneCountInString(in.RequestID) > 64 || !digestPattern.MatchString(in.Fingerprint) {
		return invalid("导出请求编号或预检摘要无效")
	}
	return nil
}

type Preset struct{ Width, Height, FPS int }

var Presets = map[string]Preset{"720p30": {1280, 720, 30}, "720p60": {1280, 720, 60}, "1080p30": {1920, 1080, 30}, "1080p60": {1920, 1080, 60}}
