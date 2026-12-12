package migration

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/future-props-lab/fpl-core/maintenance/application"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
)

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

func readSourceAuditRequest(path string) (sourcebusiness.AuditRequest, error) {
	q, err := sourcebusiness.ReadAuditRequest(path, SourceBusinessRevision)
	if err != nil {
		return sourcebusiness.AuditRequest{}, ErrSourceBusiness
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
	source := q.Request()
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
