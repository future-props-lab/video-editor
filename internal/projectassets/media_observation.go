package projectassets

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var mediaArtifactKey = regexp.MustCompile(`^media-[a-f0-9]{32}$`)

type MediaArtifact struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
}
type MediaObservation struct {
	Status   string         `json:"status"`
	Result   MediaResult    `json:"result"`
	Artifact *MediaArtifact `json:"artifact,omitempty"`
	Problem  string         `json:"problem,omitempty"`
}

func (o MediaObservation) Validate(plan MediaPlan) error {
	if _, err := plan.Bytes(); err != nil {
		return err
	}
	if o.Status != "completed" && o.Status != "failed" && o.Status != "cancelled" && o.Status != "unknown" {
		return mediaInvalid("媒体观察状态无效")
	}
	if len(o.Problem) > 4096 || len(o.Result.Probe) > 1<<20 || len(o.Result.Probe) > 0 && !json.Valid(o.Result.Probe) {
		return mediaInvalid("媒体观察超过容量")
	}
	if o.Result.Fingerprint != "" && o.Result.Fingerprint != plan.Descriptor.SHA256 {
		return mediaInvalid("媒体观察原件摘要不符")
	}
	if o.Result.RetainedArtifact != "" && (len(o.Result.RetainedArtifact) > 128 || !strings.HasPrefix(o.Result.RetainedArtifact, "media-") || strings.ContainsAny(o.Result.RetainedArtifact, "/\\\x00")) {
		return mediaInvalid("媒体保留证据编号无效")
	}
	if o.Status != "unknown" && (o.Result.ExecutionUnconfirmed || o.Result.RetainedArtifact != "") {
		return mediaInvalid("未确认的媒体处理不能作为确定结果")
	}
	if o.Artifact != nil && (!mediaArtifactKey.MatchString(o.Artifact.Key) || !mediaHash.MatchString(o.Artifact.SHA256)) {
		return mediaInvalid("媒体文件保管回执无效")
	}
	if o.Status == "completed" {
		if o.Problem != "" || o.Artifact == nil || o.Result.Fingerprint != plan.Descriptor.SHA256 || verifyMediaProbeKind(o.Result.Probe, plan.Descriptor.Kind) != nil {
			return mediaInvalid("媒体完成结果与冻结原件不符")
		}
		expected := mediaExpectedFiles(plan.Descriptor.Kind, plan.Descriptor.AssetID, o.Result.Probe)
		if len(expected) != len(o.Result.Variants) {
			return mediaInvalid("媒体完成结果缺少派生文件")
		}
		for variant, name := range expected {
			if o.Result.Variants[variant].Filename != name {
				return mediaInvalid("媒体派生文件名与原规则不符")
			}
		}
	}
	if len(o.Result.Variants) > 0 && o.Artifact == nil {
		return mediaInvalid("媒体结果缺少实际文件保管回执")
	}
	for variant, file := range o.Result.Variants {
		if variant != "proxy" && variant != "thumbnail" && variant != "waveform" || file.Filename == "" || filepath.Base(file.Filename) != file.Filename || derivedMIME(file.Filename) == "" || strings.ContainsAny(file.Filename, "\\\x00") || file.MIME != derivedMIME(file.Filename) || file.ByteSize <= 0 || file.ByteSize > 2<<30 || !mediaHash.MatchString(file.SHA256) || o.Status == "completed" && (file.Partial || file.Truncated) {
			return mediaInvalid("媒体派生描述无效")
		}
	}
	if o.Status == "completed" && !json.Valid(o.Result.Probe) {
		return mediaInvalid("媒体探测结果无效")
	}
	return nil
}

func (o MediaObservation) Bytes(plan MediaPlan) ([]byte, error) {
	if err := o.Validate(plan); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(o)
	if len(raw) > 2<<20 {
		return nil, fmt.Errorf("媒体观察超过容量")
	}
	return raw, err
}
