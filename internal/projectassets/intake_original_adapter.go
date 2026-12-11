package projectassets

import (
	"context"
	"database/sql"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

// CoreOriginalPreparer is only a scope/DTO adapter. Core still owns all private
// FD preparation, full hash/format checks and unknown cleanup evidence.
func (a CoreOriginalPreparer) Prepare(ctx context.Context, input OriginalPreparation, source *os.File) (OriginalLease, error) {
	if a.Store == nil {
		return nil, mediaUnavailable()
	}
	d := input.Description
	lease, err := a.Store.PrepareOriginal(ctx, assets.OriginalRequest{Owner: input.Owner, RequestID: input.RequestID, Filename: d.Filename, MIME: d.MIMEType, SHA256: d.ContentSHA256, ByteSize: d.ByteSize, MaxBytes: 200 << 20, Placement: assets.Asset{VideoProjectID: sql.NullString{String: input.Project, Valid: true}}}, source)
	if err != nil {
		return nil, err
	}
	return projectOriginalLease{lease}, nil
}

type projectOriginalLease struct{ OriginalLease }

func (p projectOriginalLease) Record() assets.Asset {
	record := p.OriginalLease.Record()
	record.DisplayName = contracts.DefaultAssetDisplayName(record.OriginalFilename)
	return record
}
