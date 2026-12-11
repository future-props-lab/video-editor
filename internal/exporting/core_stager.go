package exporting

import (
	"context"
	"database/sql"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// CoreOriginalStager is the only adapter between the provider-owned publication
// use case and Core's format/hash/FD-safe generic original custody mechanism.
// Core receives ordinary placement fields, never a Video task or receipt DTO.
type CoreOriginalStager struct {
	Store    *assets.Store
	MaxBytes int64
}

func (s CoreOriginalStager) Prepare(ctx context.Context, request StageRequest, source *os.File) (OriginalLease, error) {
	if s.Store == nil {
		return nil, fault.New(503, "assets_unavailable", "本应用原件组件未连接")
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	maximum := s.MaxBytes
	if maximum == 0 {
		maximum = 2 << 30
	}
	return s.Store.PrepareOriginal(ctx, assets.OriginalRequest{Owner: request.Owner, RequestID: request.RequestID, Filename: request.Filename, MIME: request.MIME, SHA256: request.SHA256, ByteSize: request.ByteSize, MaxBytes: maximum, Placement: assets.Asset{VideoProjectID: sql.NullString{String: request.Project, Valid: true}}}, source)
}
