package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func sameMediaJSON(a, b any) bool { return reflect.DeepEqual(a, b) }
func derivedMIME(name string) string {
	switch filepath.Ext(name) {
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".m4a":
		return "audio/mp4"
	case ".png":
		return "image/png"
	}
	return ""
}
func verifyMediaProbeKind(raw json.RawMessage, kind string) error {
	if kind == "font" {
		return nil
	}
	var probe struct {
		Streams []struct {
			Kind          string `json:"codec_type"`
			Width, Height int
		}
	}
	if json.Unmarshal(raw, &probe) != nil {
		return mediaInvalid("素材探测结果无效")
	}
	expected := kind
	if kind == "image" {
		expected = "video"
	}
	for _, stream := range probe.Streams {
		if stream.Kind == expected {
			if expected == "video" && (stream.Width <= 0 || stream.Height <= 0 || int64(stream.Width)*int64(stream.Height) > 64<<20) {
				return mediaInvalid("素材原始画幅超过处理容量")
			}
			return nil
		}
	}
	return mediaInvalid("素材实际流类型与描述不符")
}
func copyDerived(ctx context.Context, source, destination *os.File, descriptor DerivedFile, maximum int64) error {
	version, err := mediaVersion(source)
	if err != nil {
		return err
	}
	if version.info.Size() != descriptor.ByteSize {
		return mediaInvalid("派生原件长度已变化")
	}
	if _, err = mediafile.ValidateOriginalReader(ctx, descriptor.Filename, descriptor.MIME, source, descriptor.ByteSize, maximum); err != nil {
		return err
	}
	if descriptor.MIME == "image/png" {
		info, err := png.DecodeConfig(io.NewSectionReader(source, 0, descriptor.ByteSize))
		if err != nil || info.Width < 1 || info.Height < 1 || int64(info.Width)*int64(info.Height) > 64<<20 {
			return mediaInvalid("派生图片内容或容量无效")
		}
	}
	if err = destination.Truncate(0); err != nil {
		return err
	}
	if _, err = destination.Seek(0, 0); err != nil {
		return err
	}
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(destination, hash), mediaContextReader{ctx, io.NewSectionReader(source, 0, descriptor.ByteSize)})
	if err != nil {
		return err
	}
	if count != descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != descriptor.SHA256 {
		return mediaInvalid("派生原件完整摘要不符")
	}
	if err = version.matches(source); err != nil {
		return err
	}
	return destination.Sync()
}
func (e *MediaEngine) verifyDerivedProbe(ctx context.Context, directory, variant, name, kind string, output DerivedFile) error {
	if variant != "proxy" {
		return nil
	}
	raw, err := e.probe(ctx, directory, name, mediaInputFormat(name))
	if err != nil {
		return err
	}
	var probe struct {
		Streams []struct {
			Kind          string `json:"codec_type"`
			Codec         string `json:"codec_name"`
			Width, Height int
			Rate          string `json:"sample_rate"`
		}
	}
	if json.Unmarshal(raw, &probe) != nil {
		return mediaInvalid("派生流探测回执无效")
	}
	video, audio := false, false
	for _, stream := range probe.Streams {
		if stream.Kind == "video" {
			video = true
			if kind != "video" || stream.Width != 960 || stream.Height != 540 {
				return mediaInvalid("派生视频画幅不符")
			}
			codec := "h264"
			if output.MIME == "video/webm" {
				codec = "vp9"
			}
			if stream.Codec != codec {
				return mediaInvalid("派生视频编码不符")
			}
		}
		if stream.Kind == "audio" {
			audio = true
			codec := "aac"
			if output.MIME == "video/webm" {
				codec = "opus"
			}
			if stream.Codec != codec || stream.Rate != "48000" {
				return mediaInvalid("派生音频编码不符")
			}
		}
	}
	if kind == "video" && !video || kind == "audio" && (!audio || video) {
		return mediaInvalid("派生媒体流缺失")
	}
	return nil
}
func captureMediaOutputs(ctx context.Context, root, relative string, expected map[string]string, destinations map[string]*os.File, maximum int64, confirmed map[string]DerivedFile) (map[string]DerivedFile, error) {
	result := map[string]DerivedFile{}
	directory, err := privatefile.OpenDirectory(root, relative+"/outputs", false)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer directory.Close()
	var problem error
	for variant, name := range expected {
		source, err := directory.Open(name, 1<<63-1)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			problem = errors.Join(problem, err)
			continue
		}
		func() {
			defer source.Close()
			version, err := mediaVersion(source)
			if err != nil {
				problem = errors.Join(problem, err)
				return
			}
			if version.info.Size() == 0 {
				return
			}
			destination := destinations[variant]
			if destination == nil {
				problem = errors.Join(problem, mediaInvalid("已观察派生文件缺少保留描述符"))
				return
			}
			size := min(maximum, version.info.Size())
			if err = destination.Truncate(0); err == nil {
				_, err = destination.Seek(0, 0)
			}
			if err != nil {
				problem = errors.Join(problem, err)
				return
			}
			hash := sha256.New()
			count, err := io.Copy(io.MultiWriter(destination, hash), mediaContextReader{ctx, io.NewSectionReader(source, 0, size)})
			if err == nil && count != size {
				err = mediaInvalid("派生原件保留长度未确认")
			}
			if err == nil {
				err = destination.Sync()
			}
			if err == nil {
				err = version.matches(source)
			}
			if err != nil {
				problem = errors.Join(problem, err)
				return
			}
			descriptor := DerivedFile{Filename: name, MIME: derivedMIME(name), SHA256: hex.EncodeToString(hash.Sum(nil)), ByteSize: count, Partial: true, Truncated: version.info.Size() > maximum}
			if prior, ok := confirmed[variant]; ok && !descriptor.Truncated && prior.ByteSize == descriptor.ByteSize && prior.SHA256 == descriptor.SHA256 {
				descriptor = prior
			}
			result[variant] = descriptor
		}()
	}
	return result, problem
}
