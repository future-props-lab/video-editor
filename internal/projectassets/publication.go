package projectassets

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

// PublicationScope is created by an owned intake, never decoded from HTTP.
// Fingerprint is the source descriptor digest (upload) or copy-query digest.
type PublicationScope struct {
	Owner, Project, RequestID, Fingerprint string
	ExpectedCount                          int
}

var intakeID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s PublicationScope) Validate() error {
	if !assetID.MatchString(s.Owner) || !assetID.MatchString(s.Project) || !intakeID.MatchString(s.RequestID) || !mediaHash.MatchString(s.Fingerprint) || s.ExpectedCount < 1 || s.ExpectedCount > 100 {
		return fault.New(422, "invalid_asset_intake", "素材摄取范围无效")
	}
	return nil
}

// Original mirrors the immutable VideoAsset recorded by the original writer.
// Account/project/storage custody stays in the injected Assets component.
type Original struct {
	ID               string `json:"id"`
	OriginalFilename string `json:"original_filename"`
	MIME             string `json:"mime_type"`
	Kind             string `json:"media_kind"`
	ByteSize         int64  `json:"byte_size"`
	Revision         int64  `json:"revision"`
	DisplayName      string `json:"display_name"`
	CreatedAt        string `json:"created_at"`
}

func OriginalFrom(record assets.Asset) Original {
	return Original{record.ID, record.OriginalFilename, record.MIMEType, record.Kind, record.ByteSize, record.Revision, record.DisplayName, record.CreatedAt}
}
func ParseOriginals(raw []byte, count int) ([]Original, error) {
	var entries []map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || len(entries) != count {
		return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执条数或字段无效")
	}
	for _, entry := range entries {
		if len(entry) != 8 {
			return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执字段无效")
		}
		for _, key := range []string{"id", "original_filename", "mime_type", "media_kind", "byte_size", "revision", "display_name", "created_at"} {
			value, ok := entry[key]
			if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执缺少必要字段")
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var result []Original
	if decoder.Decode(&result) != nil || len(result) != count {
		return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执条数或字段无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执有多余内容")
	}
	seen := map[string]bool{}
	for _, record := range result {
		validTime := false
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
			if _, err := time.Parse(layout, record.CreatedAt); err == nil {
				validTime = true
				break
			}
		}
		if !assetID.MatchString(record.ID) || seen[record.ID] || !utf8.ValidString(record.OriginalFilename) || utf8.RuneCountInString(record.OriginalFilename) < 1 || utf8.RuneCountInString(record.OriginalFilename) > 1024 || utf8.RuneCountInString(record.MIME) < 1 || utf8.RuneCountInString(record.MIME) > 255 || utf8.RuneCountInString(record.Kind) < 1 || utf8.RuneCountInString(record.Kind) > 32 || record.ByteSize < 0 || record.Revision < 0 || !validTime {
			return nil, fault.New(409, "asset_receipt_invalid", "原素材写入回执内容无效")
		}
		seen[record.ID] = true
	}
	return result, nil
}

type Candidate struct {
	Record      assets.Asset
	Description contracts.OriginalDescription
}

func ValidateCandidate(scope PublicationScope, c Candidate) error {
	if err := c.Description.Validate(); err != nil {
		return err
	}
	a, d := c.Record, c.Description
	if !assetID.MatchString(a.ID) || a.OwnerID != scope.Owner || !a.VideoProjectID.Valid || a.VideoProjectID.String != scope.Project || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid || a.FolderID.Valid || a.StorageVersion < 2 || a.Revision != 0 || a.ByteSize != d.ByteSize || a.OriginalFilename != d.Filename || a.MIMEType != d.MIMEType || a.CreatedAt == "" || a.UpdatedAt == "" || a.Kind != "image" && a.Kind != "video" && a.Kind != "audio" && a.Kind != "font" {
		return fault.New(409, "asset_publication_scope_conflict", "原件准备与当前账号/项目描述不符")
	}
	if a.StorageKey == "" || a.StorageKey == "." || a.StorageKey == ".." || filepath.Base(a.StorageKey) != a.StorageKey || strings.ContainsAny(a.StorageKey, "/\\") || strings.IndexByte(a.StorageKey, 0) >= 0 {
		return fault.New(409, "asset_publication_scope_conflict", "原件存储标识无效")
	}
	return nil
}

// PublicationRollback is a positive no-commit fact. Ordinary errors retain all
// originals; in particular an ambiguous COMMIT must be queried, never repeated.
type PublicationRollback struct{ Cause error }

func (e *PublicationRollback) Error() string { return "素材发布事务已回滚" }
func (e *PublicationRollback) Unwrap() error { return e.Cause }
