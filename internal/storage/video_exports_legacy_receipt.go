package storage

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type legacyPublicationReader interface {
	RecoverLegacyPublication(context.Context, exporting.StageRequest, func(context.Context, exporting.PublishedFile) error) (*exporting.PublishedFile, error)
}

func (s *VideoExportStore) priorObservedPublication(ctx context.Context, h *OwnedVideoExport, scope exporting.StageRequest, repository exporting.PublicationRepository) (*exporting.PublishedFile, error) {
	record, err := repository.Prior(ctx, scope)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Code != "legacy_video_fingerprint_review" {
		return record, err
	}
	reader, ok := repository.(legacyPublicationReader)
	if !ok || s.originals == nil {
		return nil, fault.New(409, "render_outcome_unknown", "旧成片回执仍需本提供方核对")
	}
	return reader.RecoverLegacyPublication(ctx, scope, func(checkCtx context.Context, published exporting.PublishedFile) error {
		// readEvidence already bound the private nonce, owner, project, frozen
		// request and pin identity. No handle is returned and no Issue is called.
		if err := h.checkAttempt(checkCtx, s.db, "publishing", "completed", "settled"); err != nil {
			return err
		}
		file, actual, err := s.originals.Content(checkCtx, h.owner, published.ID)
		if err != nil {
			return err
		}
		defer file.Close()
		if actual.OwnerID != scope.Owner || !actual.VideoProjectID.Valid || actual.VideoProjectID.String != scope.Project || actual.OriginalFilename != published.OriginalFilename || actual.MIMEType != scope.MIME || actual.ByteSize != scope.ByteSize || actual.Kind != "video" {
			return fault.New(409, "render_publication_unconfirmed", "旧回执与实际原件范围不符")
		}
		return exporting.VerifyOutputOriginal(checkCtx, scope, file)
	})
}
