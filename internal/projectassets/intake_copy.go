package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

func (c *IntakeController) copySource(ctx context.Context, owner, id string) (file *os.File, description contracts.OriginalDescription, problem error) {
	file, record, err := c.config.Originals.Content(ctx, owner, id)
	if err != nil {
		var public *fault.Error
		if errors.As(err, &public) && public.Status == 404 {
			return nil, description, fault.New(422, "invalid_asset", "有素材不存在或不属于当前账号")
		}
		return nil, description, err
	}
	if file == nil {
		return nil, description, mediaUnavailable()
	}
	defer func() {
		if problem != nil {
			file.Close()
			file = nil
		}
	}()
	if record.ID != id || record.OwnerID != owner || record.VideoProjectID.Valid || record.ByteSize <= 0 {
		return file, description, fault.New(422, "invalid_asset", "有素材不存在、不属于当前账号或不可导入")
	}
	if !EditableFilename(record.OriginalFilename) {
		return file, description, fault.New(422, "unsupported_file_type", "不支持此文件类型")
	}
	if record.ByteSize > 200<<20 {
		return file, description, fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	version, err := mediaVersion(file)
	if err != nil {
		return file, description, err
	}
	if version.info.Size() != record.ByteSize {
		return file, description, mediaInvalid("来源素材实际容量与账本不符")
	}
	hash := sha256.New()
	count, err := io.Copy(hash, mediaContextReader{ctx, io.NewSectionReader(file, 0, record.ByteSize)})
	if err != nil {
		return file, description, err
	}
	if count != record.ByteSize {
		return file, description, mediaInvalid("来源素材读取不完整")
	}
	if err = version.matches(file); err != nil {
		return file, description, err
	}
	description = contracts.OriginalDescription{Filename: record.OriginalFilename, MIMEType: record.MIMEType, ByteSize: count, ContentSHA256: hex.EncodeToString(hash.Sum(nil))}
	if err = description.Validate(); err != nil {
		return file, description, err
	}
	return file, description, nil
}
