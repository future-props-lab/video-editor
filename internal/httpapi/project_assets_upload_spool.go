package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

const maximumProjectUpload int64 = 200 << 20

var uploadMIME = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)

func spoolProjectUpload(w http.ResponseWriter, r *http.Request, root string) (source *os.File, description contracts.OriginalDescription, cleanup func(), problem error) {
	cleanup = func() {}
	if _, err := privatefile.CheckRoot(root); root == "" || err != nil {
		return nil, description, cleanup, fault.New(503, "video_upload_staging_unavailable", "私有上传暂存端口未初始化")
	}
	directory, err := privatefile.OpenDirectory(filepath.Dir(root), filepath.Base(root), false)
	if err != nil {
		return nil, description, cleanup, err
	}
	files := []*os.File{}
	var cleaned sync.Once
	cleanup = func() {
		cleaned.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for _, file := range files {
				_ = directory.RemoveFile(ctx, filepath.Base(file.Name()), func(current *os.File) error {
					if current == nil {
						return nil
					}
					a, err := current.Stat()
					if err != nil {
						return err
					}
					b, err := file.Stat()
					if err != nil {
						return err
					}
					if !os.SameFile(a, b) {
						return fault.New(409, "upload_staging_changed", "上传暂存文件身份已变化")
					}
					return nil
				})
				file.Close()
			}
			directory.Close()
		})
	}
	defer func() {
		if problem != nil {
			cleanup()
			source = nil
			cleanup = func() {}
		}
	}()
	if encoding := r.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, description, cleanup, fault.New(422, "video_file_encoding_forbidden", "上传不接受内容编码")
	}
	if r.ContentLength > maximumProjectUpload+(256<<10) {
		return nil, description, cleanup, fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maximumProjectUpload+(256<<10))
	parts, err := r.MultipartReader()
	if err != nil {
		return nil, description, cleanup, fault.New(422, "invalid_asset_upload", "需要multipart upload文件字段")
	}
	for count := 0; ; count++ {
		if count >= 2000 {
			return nil, description, cleanup, fault.New(413, "upload_parts_too_many", "上传表单字段超过容量")
		}
		part, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, description, cleanup, uploadSpoolError(err)
		}
		if part.FormName() != "upload" || part.FileName() == "" {
			_, err = io.Copy(io.Discard, part)
			part.Close()
			if err != nil {
				return nil, description, cleanup, uploadSpoolError(err)
			}
			continue
		}
		file, err := os.CreateTemp(root, "incoming-video-upload-*")
		if err != nil {
			part.Close()
			return nil, description, cleanup, err
		}
		files = append(files, file)
		held, err := directory.Open(filepath.Base(file.Name()), 0)
		if err != nil {
			part.Close()
			return nil, description, cleanup, err
		}
		a, ea := held.Stat()
		b, eb := file.Stat()
		held.Close()
		if ea != nil || eb != nil || !os.SameFile(a, b) {
			part.Close()
			return nil, description, cleanup, fault.New(409, "upload_staging_changed", "上传暂存目录身份已变化")
		}
		hash := sha256.New()
		size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(part, maximumProjectUpload+1))
		part.Close()
		if err != nil {
			return nil, description, cleanup, uploadSpoolError(err)
		}
		if size > maximumProjectUpload {
			return nil, description, cleanup, fault.New(413, "file_too_large", "文件超过上传大小限制")
		}
		mime := strings.ToLower(strings.TrimSpace(strings.Split(part.Header.Get("Content-Type"), ";")[0]))
		if !uploadMIME.MatchString(mime) {
			mime = "application/octet-stream"
		}
		candidate := contracts.OriginalDescription{Filename: part.FileName(), MIMEType: mime, ByteSize: size, ContentSHA256: hex.EncodeToString(hash.Sum(nil))}
		if err = candidate.Validate(); err != nil {
			if size == 0 {
				return nil, description, cleanup, fault.New(422, "invalid_file_content", "文件内容为空")
			}
			return nil, description, cleanup, fault.New(422, "invalid_filename", "文件名无效")
		}
		if err = file.Sync(); err != nil {
			return nil, description, cleanup, err
		}
		if _, err = file.Seek(0, 0); err != nil {
			return nil, description, cleanup, err
		}
		// FastAPI's form value selects the last upload part. Discard an older
		// unsubmitted spool now, keeping descriptor use bounded to two files.
		if source != nil {
			previous := source
			_ = directory.RemoveFile(context.Background(), filepath.Base(previous.Name()), func(current *os.File) error {
				if current == nil {
					return nil
				}
				a, err := current.Stat()
				if err != nil {
					return err
				}
				b, err := previous.Stat()
				if err != nil {
					return err
				}
				if !os.SameFile(a, b) {
					return fault.New(409, "upload_staging_changed", "旧上传暂存身份已变化")
				}
				return nil
			})
			previous.Close()
			files = []*os.File{file}
		}
		source = file
		description = candidate
	}
	if source == nil {
		return nil, description, cleanup, fault.New(422, "invalid_asset_upload", "缺少upload文件字段")
	}
	return source, description, cleanup, nil
}
func uploadSpoolError(err error) error {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	return fault.New(400, "invalid_asset_upload", "上传表单未完整接收")
}
