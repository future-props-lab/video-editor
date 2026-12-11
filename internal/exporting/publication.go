package exporting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

var publicationRequest = regexp.MustCompile(`^[a-f0-9]{32}$`)

// StageRequest is provider-owned publication scope, not an HTTP payload. It is
// built from the live export's immutable result and authenticated account.
type StageRequest struct {
	Owner, Project, RequestID, Filename, MIME, SHA256 string
	ByteSize                                          int64
}

func (s StageRequest) Validate() error {
	if !idPattern.MatchString(s.Owner) || !idPattern.MatchString(s.Project) || !publicationRequest.MatchString(s.RequestID) || !digestPattern.MatchString(s.SHA256) || s.ByteSize <= 0 || (s.MIME != "video/mp4" && s.MIME != "video/quicktime" && s.MIME != "image/png") {
		return invalid("成片发布范围无效")
	}
	request := Request{Document: json.RawMessage(`{}`), StartUS: 0, EndUS: 1, Filename: s.Filename, Transparent: s.MIME == "video/quicktime", Files: []Input{}}
	if s.MIME == "image/png" {
		if !strings.HasSuffix(s.Filename, ".png") {
			return invalid("图片文件名无效")
		}
		request.Filename = strings.TrimSuffix(s.Filename, ".png") + ".mp4"
	}
	return request.Validate()
}

type OriginalLease interface {
	Record() assets.Asset
	Close() error // closes held descriptors only; never removes an unknown original
	// A lease retains its original by default, including uncertain SQL outcomes.
	DiscardKnownRollback(context.Context) error
	Committed(context.Context) error
}
type OriginalStager interface {
	Prepare(context.Context, StageRequest, *os.File) (OriginalLease, error)
}
type PublishedFile struct {
	ID               string `json:"id"`
	OriginalFilename string `json:"original_filename"`
	MIME             string `json:"mime_type"`
	Kind             string `json:"media_kind"`
	ByteSize         int64  `json:"byte_size"`
	Revision         int64  `json:"revision"`
	DisplayName      string `json:"display_name"`
	CreatedAt        string `json:"created_at"`
}

func Published(record assets.Asset) PublishedFile {
	return PublishedFile{ID: record.ID, OriginalFilename: record.OriginalFilename, MIME: record.MIMEType, Kind: record.Kind, ByteSize: record.ByteSize, Revision: record.Revision, DisplayName: record.DisplayName, CreatedAt: record.CreatedAt}
}
func ValidatePublicationRecord(scope StageRequest, record assets.Asset) error {
	if record.StorageKey == "." || record.StorageKey == ".." || filepath.Base(record.StorageKey) != record.StorageKey || strings.ContainsAny(record.StorageKey, "/\\") || strings.IndexByte(record.StorageKey, 0) >= 0 {
		return fault.New(409, "video_output_scope_conflict", "成片存储标识无效")
	}

	if !idPattern.MatchString(record.ID) || record.OwnerID != scope.Owner || !record.VideoProjectID.Valid || record.VideoProjectID.String != scope.Project || record.ProjectID.Valid || record.GalgameProjectID.Valid || record.MotionProjectID.Valid || record.FolderID.Valid || record.OriginalFilename != scope.Filename || record.MIMEType != scope.MIME || record.Kind != scope.Kind() || record.ByteSize != scope.ByteSize || record.Revision != 0 || record.StorageVersion < 2 || record.StorageKey == "" || record.CreatedAt == "" || record.UpdatedAt == "" {
		return fault.New(409, "video_output_scope_conflict", "成片准备记录与发布范围不符")
	}
	return nil
}

type PublicationRepository interface {
	Prior(context.Context, StageRequest) (*PublishedFile, error)
	Publish(context.Context, StageRequest, assets.Asset) (PublishedFile, bool, error)
}
type Publisher struct {
	Stager     OriginalStager
	Repository PublicationRepository
}

func VerifyOutputOriginal(ctx context.Context, scope StageRequest, file *os.File) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	if file == nil {
		return invalid("成片原件缺失")
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != scope.ByteSize {
		return invalid("成片原件长度不符")
	}
	if _, err = mediafile.ValidateOriginalReader(ctx, scope.Filename, scope.MIME, file, scope.ByteSize, scope.ByteSize); err != nil {
		return err
	}
	hash := sha256.New()
	count, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(file, 0, scope.ByteSize)})
	if err != nil {
		return err
	}
	if count != scope.ByteSize || hex.EncodeToString(hash.Sum(nil)) != scope.SHA256 {
		return fault.New(409, "video_output_digest_conflict", "成片原件摘要不符")
	}
	return nil
}

// Publish verifies an exact original even on request-ID replay. It never retries
// a publication after an uncertain commit and never unlinks such a lease.
func (p Publisher) Publish(ctx context.Context, scope StageRequest, source *os.File, fresh func(context.Context) error) (published PublishedFile, problem error) {
	if p.Stager == nil || p.Repository == nil {
		return PublishedFile{}, &PublicationNotSubmitted{Cause: fault.New(503, "video_output_publication_unavailable", "成片原件发布端口未连接")}
	}
	if fresh == nil {
		return PublishedFile{}, &PublicationNotSubmitted{Cause: fault.New(403, "forbidden", "需要当前账号发布授权")}
	}
	if err := fresh(ctx); err != nil {
		return PublishedFile{}, &PublicationNotSubmitted{Cause: err}
	}
	if err := VerifyOutputOriginal(ctx, scope, source); err != nil {
		return PublishedFile{}, &PublicationNotSubmitted{Cause: err}
	}
	prior, err := p.Repository.Prior(ctx, scope)
	if err != nil {
		return PublishedFile{}, err
	}
	if prior != nil {
		return *prior, nil
	}
	lease, err := p.Stager.Prepare(ctx, scope, source)
	if err != nil {
		if lease != nil {
			err = errors.Join(err, lease.Close())
		}
		return PublishedFile{}, &PublicationNotSubmitted{Cause: err}
	}
	if lease == nil {
		return PublishedFile{}, &PublicationNotSubmitted{Cause: fault.New(503, "video_output_stage_unconfirmed", "成片原件准备未确认")}
	}
	defer func() { problem = errors.Join(problem, lease.Close()) }()

	cleanup := func(discard bool) error {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if discard {
			return lease.DiscardKnownRollback(cleanupCtx)
		}
		return lease.Committed(cleanupCtx)
	}
	abort := func(problem error) (PublishedFile, error) {
		return PublishedFile{}, errors.Join(problem, cleanup(true))
	}
	record := lease.Record()
	record.DisplayName = contracts.DefaultAssetDisplayName(scope.Filename)
	if err = ValidatePublicationRecord(scope, record); err != nil {
		return abort(&PublicationNotSubmitted{Cause: err})
	}
	if err = fresh(ctx); err != nil {
		return abort(&PublicationNotSubmitted{Cause: err})
	}
	result, created, err := p.Repository.Publish(ctx, scope, record)
	if err != nil {
		// The repository explicitly certifies rollback when it is known. Any other
		// error retains this original and must be reconciled with Prior, not reissued.
		var rolledBack *PublicationRollback
		if errors.As(err, &rolledBack) {
			return abort(err)
		}
		return PublishedFile{}, err
	}
	if !created {
		if err = cleanup(true); err != nil {
			return result, err
		}
		return result, nil
	}
	if err = cleanup(false); err != nil {
		return result, err
	}
	return result, nil
}

// PublicationRollback is a positive no-commit fact from the owning repository.
// Generic network/SQL errors must not be guessed to mean rollback.
type PublicationRollback struct{ Cause error }

func (e *PublicationRollback) Error() string {
	return "成片发布事务已回滚: " + e.Cause.Error()
}
func (e *PublicationRollback) Unwrap() error { return e.Cause }

// PublicationNotSubmitted certifies that this invocation never entered the
// application's publication transaction. It does not assert that an earlier
// invocation has no receipt. In particular, a failed Prior lookup remains
// unclassified/unknown and must not be converted to a terminal failure.
// Stage/rollback cleanup may still be unknown; retain its error and original.
type PublicationNotSubmitted struct{ Cause error }

func (e *PublicationNotSubmitted) Error() string {
	return "本次成片发布事务尚未提交: " + e.Cause.Error()
}
func (e *PublicationNotSubmitted) Unwrap() error { return e.Cause }
