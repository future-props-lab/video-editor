package projectassets

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type MediaArtifacts struct{ parent *privatefile.Directory }
type mediaManifest struct {
	Version int         `json:"version"`
	Plan    MediaPlan   `json:"plan"`
	Result  MediaResult `json:"result"`
}

// OpenMediaArtifacts requires an explicitly initialized private root. It never
// discovers a legacy rendering root or creates missing service data.
func OpenMediaArtifacts(root, relative string) (*MediaArtifacts, error) {
	d, err := privatefile.OpenDirectory(root, relative, false)
	if err != nil {
		return nil, err
	}
	return &MediaArtifacts{d}, nil
}
func (s *MediaArtifacts) Close() error { return s.parent.Close() }

// Preserve stores only verified caller-owned FDs. It atomically publishes a new
// immutable directory; an engine workspace is never a public file authority.
// Any uncertain copy/publication retains its private directory for review.
func (s *MediaArtifacts) Preserve(ctx context.Context, plan MediaPlan, result MediaResult, inputs map[string]*os.File) (receipt *MediaArtifact, problem error) {
	if s == nil || s.parent == nil {
		return nil, mediaUnavailable()
	}
	if _, err := plan.Bytes(); err != nil {
		return nil, err
	}
	if len(result.Variants) > 3 || len(result.Probe) > 1<<20 {
		return nil, mediaInvalid("媒体保管输入超过容量")
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	suffix := hex.EncodeToString(nonce)
	prepared, key := "prepared-"+suffix, "media-"+suffix
	child, err := s.parent.Child(prepared, true)
	if err != nil {
		return nil, err
	}
	defer child.Close()
	// No directory with preexisting evidence may be adopted, including an empty
	// result from a previous operation. Random allocation also has an empty check.
	names, err := child.Names()
	if err != nil || len(names) > 0 {
		return nil, mediaInvalid("媒体保管目录已存在或不可用")
	}
	for variant, descriptor := range result.Variants {
		if variant != "proxy" && variant != "thumbnail" && variant != "waveform" || descriptor.ByteSize <= 0 || descriptor.ByteSize > 2<<30 || !mediaHash.MatchString(descriptor.SHA256) {
			return nil, mediaInvalid("派生文件保管范围无效")
		}
		input := inputs[variant]
		if input == nil {
			return nil, PreserveMediaUncertainty(mediaInvalid("派生文件描述符缺失"))
		}
		before, err := mediaVersion(input)
		if err != nil || before.info.Size() != descriptor.ByteSize {
			return nil, PreserveMediaUncertainty(errors.Join(err, mediaInvalid("派生文件实际容量不符")))
		}
		hash := sha256.New()
		reader := io.TeeReader(mediaContextReader{ctx, io.NewSectionReader(input, 0, descriptor.ByteSize)}, hash)
		count, err := child.Replace(ctx, variant, reader, descriptor.ByteSize, func(prior *os.File) error {
			if prior != nil {
				return mediaInvalid("不能覆盖已存在的派生原件")
			}
			return nil
		})
		if err != nil || count != descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != descriptor.SHA256 {
			return nil, PreserveMediaUncertainty(errors.Join(err, mediaInvalid("派生文件完整摘要不符")))
		}
		if err = before.matches(input); err != nil {
			return nil, PreserveMediaUncertainty(err)
		}
	}
	manifest := mediaManifest{1, plan, result}
	raw, err := json.Marshal(manifest)
	if err != nil || len(raw) > 2<<20 {
		return nil, PreserveMediaUncertainty(errors.Join(err, mediaInvalid("媒体文件清单无效")))
	}
	if _, err = child.Replace(ctx, "manifest.json", bytes.NewReader(raw), 2<<20, func(prior *os.File) error {
		if prior != nil {
			return mediaInvalid("不能覆盖媒体清单")
		}
		return nil
	}); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	sum := sha256.Sum256(raw)
	receipt = &MediaArtifact{key, hex.EncodeToString(sum[:])}
	if err = s.parent.PublishDirectory(ctx, prepared, key, func() error { return ctx.Err() }); err != nil {
		return receipt, PreserveMediaUncertainty(err)
	}
	return receipt, nil
}
func (s *MediaArtifacts) manifest(ctx context.Context, plan MediaPlan, result MediaResult, receipt MediaArtifact) (*privatefile.Directory, error) {
	if s == nil || s.parent == nil || !mediaArtifactKey.MatchString(receipt.Key) || !mediaHash.MatchString(receipt.SHA256) {
		return nil, mediaInvalid("媒体保管回执无效")
	}
	child, err := s.parent.Child(receipt.Key, false)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			child.Close()
		}
	}()
	file, err := child.Open("manifest.json", 2<<20)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(mediaContextReader{ctx, file})
	file.Close()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != receipt.SHA256 {
		return nil, mediaInvalid("媒体文件清单摘要不符")
	}
	var manifest mediaManifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&manifest) != nil || manifest.Version != 1 {
		return nil, mediaInvalid("媒体文件清单格式无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, mediaInvalid("媒体文件清单有多余内容")
	}
	// RawMessage whitespace/order is preserved in the durable receipt. The plan
	// itself is strongly typed and contains no dynamic numeric conversions.
	expectedRaw, expectedErr := json.Marshal(mediaManifest{1, plan, result})
	if expectedErr != nil || !bytes.Equal(expectedRaw, raw) {
		return nil, mediaInvalid("媒体文件清单与冻结观察不符")
	}
	failed = false
	return child, nil
}
func (s *MediaArtifacts) Open(ctx context.Context, plan MediaPlan, result MediaResult, receipt MediaArtifact, variant string) (file *os.File, problem error) {
	descriptor, exists := result.Variants[variant]
	if !exists || variant != "proxy" && variant != "thumbnail" && variant != "waveform" {
		return nil, mediaInvalid("媒体派生项不存在")
	}
	child, err := s.manifest(ctx, plan, result, receipt)
	if err != nil {
		return nil, err
	}
	defer child.Close()
	file, err = child.Open(variant, descriptor.ByteSize)
	if err != nil {
		return nil, err
	}
	defer func() {
		if problem != nil {
			file.Close()
			file = nil
		}
	}()
	version, err := mediaVersion(file)
	if err != nil || version.info.Size() != descriptor.ByteSize {
		return file, mediaInvalid("媒体派生项容量不符")
	}
	hash := sha256.New()
	count, err := io.Copy(hash, mediaContextReader{ctx, io.NewSectionReader(file, 0, descriptor.ByteSize)})
	if err != nil {
		return file, err
	}
	if count != descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != descriptor.SHA256 {
		return file, mediaInvalid("媒体派生项完整摘要不符")
	}
	if err = version.matches(file); err != nil {
		return file, err
	}
	return file, nil
}
func (s *MediaArtifacts) Verify(ctx context.Context, plan MediaPlan, observation MediaObservation) error {
	if err := observation.Validate(plan); err != nil {
		return err
	}
	if observation.Artifact == nil {
		if len(observation.Result.Variants) == 0 {
			return nil
		}
		return mediaInvalid("媒体文件保管回执缺失")
	}
	child, err := s.manifest(ctx, plan, observation.Result, *observation.Artifact)
	if err != nil {
		return err
	}
	child.Close()
	for variant := range observation.Result.Variants {
		file, err := s.Open(ctx, plan, observation.Result, *observation.Artifact, variant)
		if err != nil {
			return err
		}
		if err = file.Close(); err != nil {
			return err
		}
	}
	return nil
}
