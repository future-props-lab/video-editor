package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/application"
	"github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/schema"
	"io"
	"path/filepath"
	"strings"
)

type RuntimeAssemblyRequest struct {
	Selection         sourcebusiness.FileEvidence `json:"selection,omitempty"`
	AuditRequest      string                      `json:"audit_request"`
	ApplicationRoot   string                      `json:"application_root"`
	Originals         originals.Config            `json:"originals"`
	Metadata          originals.MetadataRequest   `json:"metadata"`
	PublicationSHA256 string                      `json:"publication_sha256,omitempty"`
}

func runtimeContract() application.Contract {
	return application.Contract{Application: "dsh-video-editor", Service: "video", Revision: SourceBusinessRevision, DatabasePath: SourceBusinessPath, Migrations: schema.Registries()["video"]}
}
func runRuntimeAssembly(ctx context.Context, args []string) (SourceAuditReport, error) {
	out := SourceAuditReport{State: "unconfirmed"}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("request", "", "private runtime assembly request")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return out, ErrSourceBusiness
	}
	if !filepath.IsAbs(*path) || filepath.Clean(*path) != *path {
		return out, ErrSourceBusiness
	}
	raw, e := privatefile.Read(*path, 64<<10)
	var q RuntimeAssemblyRequest
	if e != nil {
		return out, ErrSourceBusiness
	}
	if _, e = decodeSourceJSON(raw); e != nil {
		return out, e
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		return out, sourceFailure("runtime_request_contract")
	}
	c := runtimeContract()
	if args[0] == "activate-runtime" {
		if e = application.Activate(ctx, c, q.ApplicationRoot, q.PublicationSHA256); e != nil {
			return out, e
		}
		out.OK = true
		out.Activated = true
		out.State = "application_scope_published"
		return out, nil
	}
	audit, e := readSourceAuditRequest(q.AuditRequest)
	if e != nil {
		return out, sourceFailure("runtime_audit_request")
	}
	source := sourcebusiness.Request{SnapshotRoot: audit.SnapshotRoot, TempDir: audit.TempDir, Manifest: sourcebusiness.FileEvidence(audit.Manifest), Database: sourcebusiness.FileEvidence(audit.Database)}
	refs := []application.Reference{}
	collect := func(f SourceBusinessFact) error {
		if f.Kind == "asset" {
			refs = append(refs, application.Reference{AssetID: f.ID, Table: f.Table, Field: f.Field, ResourceID: f.ProjectID, Historical: f.Historical})
		}
		return nil
	}
	if q.Selection.Path != "" {
		// The coordinator pins the complete output hash of this provider's earlier
		// successful export. Re-attest exact source bytes/schema with the public
		// Reader; imported original authority still requires live Core inventory,
		// stopped ownership, format validation and actual projection receipts.
		raw, e := privatefile.Read(q.Selection.Path, 256<<20)
		var plan selectionFile
		if e != nil || int64(len(raw)) != q.Selection.Bytes || hashString(raw) != q.Selection.SHA256 || json.Unmarshal(raw, &plan) != nil || plan.Provider != "video" || plan.OwnerID != audit.OwnerID || plan.Version != 1 || !plan.Summary.DatabaseReferencesComplete || !plan.Summary.SourceAttested || plan.Summary.BundleComplete {
			return out, sourceFailure("selection_checkpoint")
		}
		verified := false
		e = SourceBusinessReader().WithVerifiedDatabase(ctx, source, func(db *sql.DB, b sourcebusiness.Binding) error {
			if _, e := validateSourceDatabase(ctx, db); e != nil {
				return e
			}
			expected := b.Summary()
			if expected != plan.Summary.Source || expected.DatabaseSHA256 != source.Database.SHA256 || expected.ManifestSHA256 != source.Manifest.SHA256 {
				return ErrSourceBusiness
			}
			for _, raw := range plan.Selectors {
				var f SourceBusinessFact
				if json.Unmarshal(raw, &f) != nil || f.OwnerID != audit.OwnerID {
					return ErrSourceBusiness
				}
				if e := collect(f); e != nil {
					return e
				}
			}
			verified = true
			return b.Validate()
		})
		if e != nil || !verified {
			return out, sourceFailure("selection_source_recheck")
		}
	} else {
		summary, e := ReadSourceBusiness(ctx, SourceBusinessReader(), source, audit.OwnerID, collect)
		if e != nil {
			return out, e
		}
		if !summary.SourceAttested || !summary.DatabaseReferencesComplete {
			return out, ErrSourceBusiness
		}
	}

	if _, e = application.Stage(ctx, c, source, q.ApplicationRoot, audit.OwnerID, validateRuntimeHistory); e != nil {
		return out, fmt.Errorf("business_stage: %w", e)
	}
	core, e := originals.Open(ctx, q.Originals)
	if e != nil {
		return out, e
	}
	defer core.Close()
	e = core.WithInventory(ctx, q.Metadata, audit.OwnerID, func(inventory originals.Inventory) error {
		result, e := application.AssembleOriginals(ctx, c, q.ApplicationRoot, audit.OwnerID, refs, core, inventory, allowAbsentHistory)
		if e != nil {
			return e
		}
		out.Assembly = &result
		return nil
	})
	if e != nil {
		return out, fmt.Errorf("original_assembly: %w", e)
	}
	out.OK = true
	out.State = "verified_stopped"
	return out, nil
}
func validateRuntimeHistory(ctx context.Context, db *sql.DB) error {
	for _, sql := range []string{`SELECT count(*) FROM video_reference_mutations WHERE state NOT IN ('delivered','aborted')`, `SELECT count(*) FROM video_editor_tasks WHERE status NOT IN ('completed','failed','cancelled')`, `SELECT count(*) FROM video_import_batches WHERE state NOT IN ('published','discarded')`} {
		var count int
		if db.QueryRowContext(ctx, sql).Scan(&count) != nil || count != 0 {
			return ErrSourceBusiness
		}
	}
	var value string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&value) != nil || value != "ok" {
		return ErrSourceBusiness
	}
	return nil
}
func allowAbsentHistory(ctx context.Context, db *sql.DB, r application.Reference) error {
	if !r.Historical {
		return ErrSourceBusiness
	}
	switch r.Table {
	case "video_editor_tasks", "video_editor_operation_batches", "video_render_dispatches", "video_media_dispatches", "video_reference_mutations", "video_import_batches":
		return nil
	}
	return ErrSourceBusiness
}
