package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// SelectionReceipt contains no owner IDs, document bodies or original locators.
// This is a database retention plan, never an account publication receipt.
type SelectionReceipt struct {
	State       string                `json:"state"`
	SHA256      string                `json:"sha256"`
	Bytes       int64                 `json:"bytes"`
	Selectors   int                   `json:"selectors"`
	Occurrences int64                 `json:"reference_occurrences"`
	Summary     SourceBusinessSummary `json:"summary"`
}
type selectionFile struct {
	Version     int                   `json:"version"`
	Provider    string                `json:"provider"`
	OwnerID     string                `json:"owner_id"`
	Summary     SourceBusinessSummary `json:"summary"`
	Occurrences int64                 `json:"reference_occurrences"`
	Selectors   []json.RawMessage     `json:"selectors"`
}

func selectionOverlap(a, b string) bool {
	rel, e := filepath.Rel(a, b)
	return e != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ExportSourceBusinessSelection writes only after the public Source reader and
// the provider's complete schema/reference walk both succeed. Failed or unknown
// histories leave no partial plan. Output is private and bound to source hashes;
// a conflicting previous plan is never replaced. No jobs or services are run.
func ExportSourceBusinessSelection(ctx context.Context, q sourcebusiness.Request, owner, output string) (SelectionReceipt, error) {
	var receipt SelectionReceipt
	if !sourceID(owner) || !filepath.IsAbs(output) || filepath.Clean(output) != output {
		return receipt, ErrSourceBusiness
	}
	for _, p := range []string{q.SnapshotRoot, q.TempDir} {
		if selectionOverlap(p, output) || selectionOverlap(output, p) {
			return receipt, ErrSourceBusiness
		}
	}
	parent := filepath.Dir(output)
	if _, e := privatefile.CheckRoot(parent); e != nil {
		return receipt, ErrSourceBusiness
	}
	d, e := privatefile.OpenDirectory(filepath.Dir(parent), filepath.Base(parent), false)
	if e != nil {
		return receipt, ErrSourceBusiness
	}
	defer d.Close()
	file := selectionFile{Version: 1, Provider: "video", OwnerID: owner, Selectors: []json.RawMessage{}}
	seen := map[string]bool{}
	summary, e := ReadSourceBusiness(ctx, SourceBusinessReader(), q, owner, func(f SourceBusinessFact) error {
		file.Occurrences++
		if file.Occurrences > 50_000_000 {
			return ErrSourceBusiness
		}
		// Explicit private serialization exists only in this offline export. Normal
		// fmt/JSON on SourceBusinessFact continues to refuse disclosure.
		type privateFact SourceBusinessFact
		raw, e := json.Marshal(privateFact(f))
		if e != nil {
			return ErrSourceBusiness
		}
		key := string(raw)
		if seen[key] {
			return nil
		}
		if len(seen) >= 1_000_000 {
			return ErrSourceBusiness
		}
		seen[key] = true
		file.Selectors = append(file.Selectors, raw)
		return nil
	})
	if e != nil {
		return receipt, e
	}
	if !summary.SourceAttested || !summary.DatabaseReferencesComplete || summary.BundleComplete || summary.References != file.Occurrences {
		return receipt, ErrSourceBusiness
	}
	file.Summary = summary
	sort.Slice(file.Selectors, func(i, j int) bool { return bytes.Compare(file.Selectors[i], file.Selectors[j]) < 0 })
	raw, e := json.Marshal(file)
	if e != nil || len(raw) >= 256<<20 {
		return receipt, ErrSourceBusiness
	}
	raw = append(raw, '\n')
	_, e = d.Replace(ctx, filepath.Base(output), bytes.NewReader(raw), 256<<20, func(f *os.File) error {
		if f == nil {
			return nil
		}
		st, e := f.Stat()
		if e != nil || st.Mode().Perm()&0077 != 0 || st.Size() != int64(len(raw)) {
			return ErrSourceBusiness
		}
		old, e := io.ReadAll(io.LimitReader(f, int64(len(raw))+1))
		if e != nil || !bytes.Equal(old, raw) {
			return ErrSourceBusiness
		}
		return nil
	})
	if e != nil {
		return receipt, ErrSourceBusiness
	}
	return SelectionReceipt{State: "database_references_verified_only", SHA256: hashString(raw), Bytes: int64(len(raw)), Selectors: len(file.Selectors), Occurrences: file.Occurrences, Summary: summary}, nil
}
