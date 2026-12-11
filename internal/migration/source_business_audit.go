package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/application"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type auditEvidence struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// SourceAuditRequest must live in a private local file. It describes an explicit
// frozen source, its manifest and scratch directory; it grants no runtime access.
type SourceAuditRequest struct {
	SourceRevision string        `json:"source_revision"`
	SnapshotRoot   string        `json:"snapshot_root"`
	Manifest       auditEvidence `json:"manifest"`
	Database       auditEvidence `json:"database"`
	TempDir        string        `json:"temp_dir"`
	OwnerID        string        `json:"owner_id"`
	Output         string        `json:"output,omitempty"`
}
type SourceAuditReport struct {
	MediaFiles      int                         `json:"media_files,omitempty"`
	MediaTreeSHA256 string                      `json:"media_tree_sha256,omitempty"`
	Assembly        *application.AssemblyResult `json:"assembly,omitempty"`
	FailurePhase    string                      `json:"failure_phase,omitempty"`
	OK              bool                        `json:"ok"`
	Activated       bool                        `json:"activated"`
	State           string                      `json:"state"`
	Summary         *SourceBusinessSummary      `json:"summary,omitempty"`
	Selection       *SelectionReceipt           `json:"selection,omitempty"`
}

func readSourceAuditRequest(path string) (SourceAuditRequest, error) {
	var q SourceAuditRequest
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return q, ErrSourceBusiness
	}
	parent := filepath.Dir(path)
	if _, e := privatefile.CheckRoot(parent); e != nil {
		return q, ErrSourceBusiness
	}
	d, e := privatefile.OpenDirectory(filepath.Dir(parent), filepath.Base(parent), false)
	if e != nil {
		return q, ErrSourceBusiness
	}
	defer d.Close()
	f, e := d.Open(filepath.Base(path), 32<<10)
	if e != nil {
		return q, ErrSourceBusiness
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Mode().Perm()&0077 != 0 {
		return q, ErrSourceBusiness
	}
	raw, e := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	if e != nil || len(raw) > 32<<10 {
		return q, ErrSourceBusiness
	}
	if _, e = decodeSourceJSON(raw); e != nil {
		return q, ErrSourceBusiness
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || q.SourceRevision != SourceBusinessRevision || !sourceID(q.OwnerID) {
		return SourceAuditRequest{}, ErrSourceBusiness
	}
	return q, nil
}

// RunSourceAudit is the offline CLI boundary. Its public report contains counts
// and hashes only. Private locators are exported only to the explicit output.
func RunSourceAudit(ctx context.Context, args []string) (SourceAuditReport, error) {
	if len(args) > 0 && args[0] == "import-source-media" {
		return importSourceMedia(ctx, args[1:])
	}
	if len(args) > 0 && (args[0] == "assemble-runtime" || args[0] == "activate-runtime") {
		out, err := runRuntimeAssembly(ctx, args)
		if err != nil {
			var failure *application.Failure
			if errors.As(err, &failure) {
				out.FailurePhase = failure.Phase
			} else {
				var providerFailure *SourceBusinessFailure
				if errors.As(err, &providerFailure) {
					out.FailurePhase = providerFailure.Phase
				} else {
					out.FailurePhase = "runtime_request_or_source"
				}
			}
		}
		return out, err
	}
	out, err := runSourceAudit(ctx, args)
	if err != nil {
		var failure *SourceBusinessFailure
		if errors.As(err, &failure) {
			out.FailurePhase = failure.Phase
		} else {
			out.FailurePhase = "audit_request_or_output"
		}
	}
	return out, err
}
func runSourceAudit(ctx context.Context, args []string) (SourceAuditReport, error) {
	out := SourceAuditReport{State: "unconfirmed"}
	if len(args) == 0 || args[0] != "inspect" && args[0] != "export-selectors" {
		return out, ErrSourceBusiness
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	request := flags.String("request", "", "private source audit request")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *request == "" {
		return out, ErrSourceBusiness
	}
	q, e := readSourceAuditRequest(*request)
	if e != nil {
		return out, e
	}
	source := sourcebusiness.Request{SnapshotRoot: q.SnapshotRoot, TempDir: q.TempDir, Manifest: sourcebusiness.FileEvidence(q.Manifest), Database: sourcebusiness.FileEvidence(q.Database)}
	if args[0] == "export-selectors" {
		r, e := ExportSourceBusinessSelection(ctx, source, q.OwnerID, q.Output)
		if e != nil {
			return out, e
		}
		out.OK = true
		out.State = r.State
		out.Selection = &r
		return out, nil
	}
	if q.Output != "" {
		return out, ErrSourceBusiness
	}
	s, e := ReadSourceBusiness(ctx, SourceBusinessReader(), source, q.OwnerID, func(SourceBusinessFact) error { return nil })
	if e != nil {
		return out, e
	}
	out.OK = true
	out.State = "database_references_unresolved"
	if s.DatabaseReferencesComplete {
		out.State = "database_references_verified_only"
	}
	out.Summary = &s
	return out, nil
}
