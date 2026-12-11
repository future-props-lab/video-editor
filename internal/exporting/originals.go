package exporting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

// CopyOriginal is the one account/project/header/digest check used both before
// export pin preparation and before native execution. A nil sink verifies only;
// no path, secret or mutable database handle is returned to the caller.
func CopyOriginal(ctx context.Context, originals Originals, owner, projectID string, input Input, sink io.Writer, remaining int64) (assets.Asset, error) {
	if originals == nil {
		return assets.Asset{}, engineUnavailable()
	}
	file, record, err := originals.Content(ctx, owner, input.ID)
	if err != nil {
		return record, err
	}
	if file == nil {
		return record, engineUnavailable()
	}
	defer file.Close()
	if record.ID != input.ID || record.OwnerID != owner || !record.VideoProjectID.Valid || record.VideoProjectID.String != projectID || record.ProjectID.Valid || record.GalgameProjectID.Valid || record.MotionProjectID.Valid {
		return record, fault.New(404, "not_found", "导出原件不属于当前项目")
	}
	if record.ByteSize < 0 || remaining < 0 || record.ByteSize > remaining {
		return record, fault.New(413, "export_capacity_exceeded", "导出原件总量超过容量")
	}
	if _, err = mediafile.ValidateOriginalReader(ctx, record.OriginalFilename, record.MIMEType, file, record.ByteSize, remaining); err != nil {
		return record, err
	}
	if sink == nil {
		sink = io.Discard
	}
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(sink, hash), io.LimitReader(contextReader{ctx, io.NewSectionReader(file, 0, record.ByteSize+1)}, record.ByteSize+1))
	if err != nil {
		return record, err
	}
	if count != record.ByteSize || hex.EncodeToString(hash.Sum(nil)) != input.SHA256 {
		return record, fault.New(409, "source_changed", "冻结导出原件摘要与当前内容不匹配")
	}
	return record, nil
}
func VerifyOriginals(ctx context.Context, originals Originals, owner, projectID string, files []Input) error {
	var total int64
	for _, input := range files {
		record, err := CopyOriginal(ctx, originals, owner, projectID, input, nil, MaxInputBytes-total)
		if err != nil {
			return err
		}
		total += record.ByteSize
	}
	return nil
}
