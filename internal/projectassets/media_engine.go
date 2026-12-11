package projectassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Process writes verified derivatives only to caller-owned empty private FDs.
// It owns no task/authorization or UI path, and never marks an asset ready.
func (e *MediaEngine) Process(ctx context.Context, descriptor MediaDescriptor, source *os.File, destinations map[string]*os.File) (result MediaResult, problem error) {
	result = MediaResult{Variants: map[string]DerivedFile{}}
	if err := e.Ready(); err != nil {
		return result, err
	}
	inputLimit, outputLimit, timeout := e.limits()
	if !assetID.MatchString(descriptor.AssetID) || !EditableFilename(descriptor.Filename) || !mediaHash.MatchString(descriptor.SHA256) || descriptor.ByteSize <= 0 || descriptor.ByteSize > inputLimit {
		return result, mediaInvalid("素材输入范围或容量无效")
	}
	version, err := mediaVersion(source)
	if err != nil || version.info.Size() != descriptor.ByteSize {
		return result, mediaInvalid("素材输入描述符无效")
	}
	info, err := mediafile.ValidateOriginalReader(ctx, descriptor.Filename, descriptor.MIME, source, descriptor.ByteSize, inputLimit)
	if err != nil {
		return result, err
	}
	if info.Kind != descriptor.Kind || info.MIME != descriptor.MIME {
		return result, mediaInvalid("素材原件类型与描述不符")
	}
	container, err := validatedMediaFormat(info, source)
	if err != nil {
		return result, err
	}
	for variant, file := range destinations {
		if variant != "proxy" && variant != "thumbnail" && variant != "waveform" {
			return result, mediaInvalid("派生目标范围无效")
		}
		if file == nil {
			return result, mediaInvalid("派生目标描述符缺失")
		}
		stat, err := file.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != 0 || stat.Mode().Perm()&0077 != 0 {
			return result, mediaInvalid("派生目标必须为私有空文件")
		}
		for other, previous := range destinations {
			if other == variant || previous == nil {
				continue
			}
			prior, err := previous.Stat()
			if err != nil || os.SameFile(stat, prior) {
				return result, mediaInvalid("派生目标描述符重复或无效")
			}
		}
	}
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	workspace, err := os.MkdirTemp(e.config.Staging, "media-")
	if err != nil {
		return result, err
	}
	expected := map[string]string{}
	defer func() {
		retain := MediaUnconfirmed(problem)
		// An unconfirmed owned process may still change its output. Do not read or
		// delete that workspace until its process owner confirms recovery.
		if problem != nil && !retain {
			captureCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			captured, captureErr := captureMediaOutputs(captureCtx, e.config.Staging, filepath.Base(workspace), expected, destinations, outputLimit, result.Variants)
			cancel()
			if len(captured) > 0 {
				result.Variants = captured
			}
			truncated := false
			for _, file := range captured {
				truncated = truncated || file.Truncated
			}
			if captureErr != nil || truncated {
				retain = true
				problem = errors.Join(problem, captureErr)
			}
		}
		if !retain {
			if cleanupErr := os.RemoveAll(workspace); cleanupErr != nil {
				retain = true
				problem = errors.Join(problem, cleanupErr)
			}
		}
		if retain {
			result.ExecutionUnconfirmed = true
			result.RetainedArtifact = filepath.Base(workspace)
			problem = PreserveMediaUncertainty(problem)
		}
	}()
	staged, err := os.OpenFile(filepath.Join(workspace, "original"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return result, err
	}
	defer staged.Close()
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(staged, hash), mediaContextReader{ctx, io.NewSectionReader(source, 0, descriptor.ByteSize)})
	if err != nil {
		return result, err
	}
	if count != descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != descriptor.SHA256 {
		return result, mediaInvalid("素材原件完整摘要不符")
	}
	if err = version.matches(source); err != nil {
		return result, err
	}
	if err = staged.Sync(); err != nil {
		return result, err
	}
	stagedVersion, err := mediaVersion(staged)
	if err != nil {
		return result, err
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if descriptor.Kind == "font" {
		result.Probe = json.RawMessage(`{"mediaKind":"font"}`)
	} else {
		result.Probe, err = e.probe(runCtx, workspace, "original", container)
		if err != nil {
			return result, err
		}
	}
	if err = verifyMediaProbeKind(result.Probe, descriptor.Kind); err != nil {
		return result, err
	}
	expected = mediaExpectedFiles(descriptor.Kind, descriptor.AssetID, result.Probe)
	for variant := range expected {
		if destinations[variant] == nil {
			return result, mediaInvalid("缺少对应派生输出描述符")
		}
	}
	body, err := json.Marshal(map[string]any{"schema_version": 1, "operation": "project-media", "asset_id": descriptor.AssetID, "kind": descriptor.Kind, "probe": result.Probe, "max_output_bytes": outputLimit, "input_format": container})
	if err != nil {
		return result, err
	}
	response, err := e.localOutput(runCtx, workspace, e.config.Python, []string{"-I", "-B", e.config.Script}, body, 2<<20)
	if err != nil {
		return result, err
	}
	var reply struct {
		Schema      int                    `json:"schema_version"`
		Probe       json.RawMessage        `json:"probe"`
		Fingerprint string                 `json:"fingerprint"`
		Variants    map[string]DerivedFile `json:"variants"`
		Error       *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	decoder := json.NewDecoder(bytes.NewReader(response))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reply) != nil || reply.Schema != 1 {
		return result, mediaInvalid("素材处理协议无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return result, mediaInvalid("素材处理协议有多余数据")
	}
	if reply.Error != nil {
		return result, mediaInvalid("素材处理未完成")
	}
	if reply.Fingerprint != descriptor.SHA256 || len(reply.Variants) != len(expected) || !bytes.Equal(reply.Probe, result.Probe) {
		// Compare JSON values rather than whitespace/field order below.
		var a, b any
		da, db := json.NewDecoder(bytes.NewReader(reply.Probe)), json.NewDecoder(bytes.NewReader(result.Probe))
		da.UseNumber()
		db.UseNumber()
		if reply.Fingerprint != descriptor.SHA256 || len(reply.Variants) != len(expected) || da.Decode(&a) != nil || db.Decode(&b) != nil || !sameMediaJSON(a, b) {
			return result, mediaInvalid("素材处理结果与冻结原件不符")
		}
	}
	outputs, err := privatefile.OpenDirectory(e.config.Staging, filepath.Base(workspace)+"/outputs", false)
	if err != nil {
		return result, err
	}
	defer outputs.Close()
	for variant, name := range expected {
		output, exists := reply.Variants[variant]
		if !exists || output.Filename != name || output.MIME != derivedMIME(name) || output.ByteSize <= 0 || output.ByteSize > outputLimit || !mediaHash.MatchString(output.SHA256) || output.Partial || output.Truncated {
			return result, mediaInvalid("派生文件回执无效")
		}
		file, err := outputs.Open(name, outputLimit)
		if err != nil {
			return result, err
		}
		err = copyDerived(ctx, file, destinations[variant], output, outputLimit)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return result, errors.Join(err, closeErr)
		}
		if err = e.verifyDerivedProbe(runCtx, workspace, variant, "outputs/"+name, descriptor.Kind, output); err != nil {
			return result, err
		}
		result.Variants[variant] = output
	}
	if err = stagedVersion.matches(staged); err != nil {
		return result, err
	}
	hash.Reset()
	count, err = io.Copy(hash, mediaContextReader{ctx, io.NewSectionReader(source, 0, descriptor.ByteSize)})
	if err != nil {
		return result, err
	}
	if count != descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != descriptor.SHA256 {
		return result, mediaInvalid("处理期间原件完整摘要已变化")
	}
	if err = version.matches(source); err != nil {
		return result, err
	}
	result.Fingerprint = descriptor.SHA256
	return result, nil
}
