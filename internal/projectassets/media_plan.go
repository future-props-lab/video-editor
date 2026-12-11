package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type MediaPlan struct {
	ID         string          `json:"id"`
	Owner      string          `json:"owner"`
	Project    string          `json:"project"`
	IntakeID   string          `json:"intake_id"`
	Descriptor MediaDescriptor `json:"descriptor"`
}

func (p MediaPlan) Bytes() ([]byte, error) {
	d := p.Descriptor
	if !assetID.MatchString(p.ID) || !assetID.MatchString(p.Owner) || !assetID.MatchString(p.Project) || p.IntakeID != "" && !intakeID.MatchString(p.IntakeID) || !assetID.MatchString(d.AssetID) || !mediaHash.MatchString(d.SHA256) || d.ByteSize <= 0 || !EditableFilename(d.Filename) || d.Kind != "video" && d.Kind != "audio" && d.Kind != "image" && d.Kind != "font" {
		return nil, mediaInvalid("素材处理冻结范围无效")
	}
	if err := (contracts.OriginalDescription{Filename: d.Filename, MIMEType: d.MIME, ByteSize: d.ByteSize, ContentSHA256: d.SHA256}).Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

type OriginalReader interface {
	Content(context.Context, string, string) (*os.File, assets.Asset, error)
}

// ReadVerifiedOriginal keeps account/project/immutable descriptor checks with
// the provider. It opens only through Assets' public FD port and preserves its
// version/complete SHA before handing that FD to the owned processing use case.
func ReadVerifiedOriginal(ctx context.Context, reader OriginalReader, owner, project string, fact OriginalFact) (file *os.File, problem error) {
	if reader == nil {
		return nil, mediaUnavailable()
	}
	file, record, err := reader.Content(ctx, owner, fact.Original.ID)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, mediaUnavailable()
	}
	defer func() {
		if problem != nil {
			file.Close()
			file = nil
		}
	}()
	d := fact.Description
	if record.OwnerID != owner || !record.VideoProjectID.Valid || record.VideoProjectID.String != project || record.ProjectID.Valid || record.GalgameProjectID.Valid || record.MotionProjectID.Valid || record.OriginalFilename != d.Filename || record.MIMEType != d.MIMEType || record.Kind != fact.Original.Kind || record.ByteSize != d.ByteSize {
		return file, mediaInvalid("原件与当前账号/项目冻结范围不符")
	}
	version, err := mediaVersion(file)
	if err != nil {
		return file, err
	}
	if version.info.Size() != d.ByteSize {
		return file, mediaInvalid("原件实际容量与冻结描述不符")
	}
	hash := sha256.New()
	count, err := io.Copy(hash, mediaContextReader{ctx, io.NewSectionReader(file, 0, d.ByteSize)})
	if err != nil {
		return file, err
	}
	if count != d.ByteSize || hex.EncodeToString(hash.Sum(nil)) != d.ContentSHA256 {
		return file, mediaInvalid("原件完整摘要与冻结事实不符")
	}
	if err = version.matches(file); err != nil {
		return file, err
	}
	return file, nil
}
