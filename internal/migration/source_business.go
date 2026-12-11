// Package migration describes frozen Source facts. It never starts old tasks,
// publishes a database, or grants an account access to a new application root.
package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
)

const SourceBusinessRevision = "ef9839797833729c62b7e01eadba1ae323ec03dd"
const SourceBusinessPath = ".runtime/independent-services/targets/video/service.db"
const sourceLedgerLength = 12
const maxSourceCell = 16 << 20
const maxSourceRows = 1000000
const maxSourceIdentities = 100000

var ErrSourceBusiness = errors.New("视频来源业务事实未验证；不得发布或执行")

func SourceBusinessReader() sourcebusiness.Reader {
	return sourcebusiness.Reader{Contract: sourcebusiness.Contract{Provider: "video", SourceRevision: SourceBusinessRevision, DatabasePath: SourceBusinessPath, MaximumBytes: 2 << 30}}
}

type SourceDatabaseReader interface {
	WithVerifiedDatabase(context.Context, sourcebusiness.Request, func(*sql.DB, sourcebusiness.Binding) error) error
}

// SourceBusinessFact is private custody input, not a public response. ID can be
// an original, a provider receipt, or a derivative locator as indicated by Kind.
// ProjectID always remains the Video scope; TargetProjectID is an explicitly
// named external project, never an inferred Video owner.
type SourceBusinessFact struct {
	OwnerID, ProjectID, TargetProjectID, TargetService string
	Kind, ID, Table, Field                             string
	Historical                                         bool
}

func (SourceBusinessFact) MarshalJSON() ([]byte, error) { return nil, ErrSourceBusiness }
func (SourceBusinessFact) Format(s fmt.State, _ rune) {
	io.WriteString(s, "SourceBusinessFact(private)")
}

type SourceBusinessSummary struct {
	Version                                              int                    `json:"version"`
	Scope                                                string                 `json:"scope"`
	SourceAttested                                       bool                   `json:"source_attested"`
	DatabaseReferencesComplete                           bool                   `json:"database_references_complete"`
	BundleComplete                                       bool                   `json:"bundle_complete"`
	Source                                               sourcebusiness.Summary `json:"source"`
	Rows                                                 map[string]int64       `json:"rows"`
	ArchiveTables                                        map[string]int64       `json:"archive_tables"`
	References, ExternalReferences, HistoricalReferences int64
	SHA256                                               string   `json:"sha256"`
	Unresolved                                           []string `json:"unresolved"`
	ExternalRequirements                                 []string `json:"external_requirements"`
}

// ReadSourceBusiness yields only the requested owner's known references. The
// caller MUST treat all yields as provisional until this returns nil. Unknown
// tables are counted globally without yielding any of their rows. Reader is a
// trusted local port, not an HTTP-selected implementation.
func ReadSourceBusiness(ctx context.Context, reader SourceDatabaseReader, request sourcebusiness.Request, owner string, yield func(SourceBusinessFact) error) (SourceBusinessSummary, error) {
	if reader == nil || !sourceID(owner) || yield == nil {
		return SourceBusinessSummary{}, ErrSourceBusiness
	}
	var result SourceBusinessSummary
	callbacks := 0
	checked := false
	err := reader.WithVerifiedDatabase(ctx, request, func(db *sql.DB, b sourcebusiness.Binding) error {
		callbacks++
		if callbacks != 1 || b.Validate() != nil {
			return ErrSourceBusiness
		}
		binding := b.Summary()
		if binding.Provider != "video" || binding.SourceRevision != SourceBusinessRevision || binding.DatabasePath != SourceBusinessPath || binding.DatabaseSHA256 != request.Database.SHA256 || binding.DatabaseBytes != request.Database.Bytes || binding.ManifestSHA256 != request.Manifest.SHA256 {
			return ErrSourceBusiness
		}
		var err error
		result, err = selectSourceBusiness(ctx, db, owner, yield)
		if err != nil {
			return err
		}
		if b.Validate() != nil {
			return sourceFailure("reader_binding_expired")
		}
		result.Source = binding
		checked = true
		return nil
	})
	if err != nil || !checked || callbacks != 1 || ctx.Err() != nil {
		var failure *SourceBusinessFailure
		if errors.As(err, &failure) {
			return SourceBusinessSummary{}, failure
		}
		return SourceBusinessSummary{}, sourceFailure("frozen_source_reader")
	}
	result.SourceAttested = true
	return result, nil
}

func sourceID(v string) bool {
	if len(v) < 1 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
func factDigest(f SourceBusinessFact) []byte {
	type privateFact SourceBusinessFact
	b, _ := json.Marshal(privateFact(f))
	return append(b, '\n')
}
func emptySourceSummary() SourceBusinessSummary {
	return SourceBusinessSummary{Version: 1, Scope: "known_video_business_database", Rows: map[string]int64{}, ArchiveTables: map[string]int64{}, ExternalRequirements: []string{
		"identity_owner_attestation", "assets_originals_and_all_reference_history", "rendering_jobs_receipts_and_derivative_sidefiles", "cross_application_segment_handoffs", "snapshot_archives_and_asset_write_receipts", "account_full_import_publication_gate",
	}}
}
func hashString(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// SourceBusinessFailure contains a fixed provider phase, never a row/body/ID.
type SourceBusinessFailure struct{ Phase string }

func (e *SourceBusinessFailure) Error() string { return "来源业务核验失败：" + e.Phase }
func (e *SourceBusinessFailure) Unwrap() error { return ErrSourceBusiness }
func sourceFailure(phase string) error         { return &SourceBusinessFailure{Phase: phase} }
