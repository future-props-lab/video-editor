package migration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
)

func TestSourceAuditExportsOnlyVerifiedPrivatePlan(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	q = freezeFixture(t, q, db)
	os.Chmod(filepath.Dir(q.SnapshotRoot), 0700)
	dir := filepath.Join(filepath.Dir(q.SnapshotRoot), "selection")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	output := filepath.Join(dir, "plan.json")
	r, e := ExportSourceBusinessSelection(context.Background(), q, "owner-a", output)
	if e != nil || r.Selectors == 0 || r.Occurrences < int64(r.Selectors) || r.Summary.BundleComplete {
		t.Fatal("export", e)
	}
	raw, e := os.ReadFile(output)
	if e != nil || hashString(raw) != r.SHA256 || int64(len(raw)) != r.Bytes {
		t.Fatal("export digest", e)
	}
	st, _ := os.Stat(output)
	if st.Mode().Perm() != 0600 {
		t.Fatal("output permissions")
	}
	var file selectionFile
	if json.Unmarshal(raw, &file) != nil || file.OwnerID != "owner-a" || file.Provider != "video" || len(file.Selectors) != r.Selectors {
		t.Fatal("private plan binding")
	}
	again, e := ExportSourceBusinessSelection(context.Background(), q, "owner-a", output)
	if e != nil || again.SHA256 != r.SHA256 {
		t.Fatal("retry", e)
	}
	if e = os.WriteFile(output, []byte("conflicting evidence"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ExportSourceBusinessSelection(context.Background(), q, "owner-a", output); e == nil {
		t.Fatal("replaced prior evidence")
	}
	after, _ := os.ReadFile(output)
	if string(after) != "conflicting evidence" {
		t.Fatal("changed conflict")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	absent := filepath.Join(dir, "failed.json")
	if _, e = ExportSourceBusinessSelection(cancelled, q, "owner-a", absent); e == nil {
		t.Fatal("cancel accepted")
	}
	if _, e = os.Lstat(absent); !os.IsNotExist(e) {
		t.Fatal("partial output")
	}
	for _, path := range []string{q.Database.Path, filepath.Join(q.TempDir, "plan.json")} {
		if _, e = ExportSourceBusinessSelection(context.Background(), q, "owner-a", path); e == nil {
			t.Fatal("unsafe output accepted")
		}
	}
}
func TestSourceAuditCLIPrivateRequestAndPublicReport(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	q = freezeFixture(t, q, db)
	os.Chmod(filepath.Dir(q.SnapshotRoot), 0700)
	dir := filepath.Join(filepath.Dir(q.SnapshotRoot), "audit")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "request.json")
	request := sourcebusiness.AuditRequest{SourceRevision: SourceBusinessRevision, SnapshotRoot: q.SnapshotRoot, Manifest: sourcebusiness.AuditEvidence(q.Manifest), Database: sourcebusiness.AuditEvidence(q.Database), TempDir: q.TempDir, OwnerID: "owner-a"}
	raw, _ := json.Marshal(request)
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := RunSourceAudit(context.Background(), []string{"inspect", "--request", path})
	if e != nil || !r.OK || r.Activated || r.Summary == nil || !r.Summary.DatabaseReferencesComplete {
		t.Fatal("inspect", e)
	}
	public, _ := json.Marshal(r)
	if strings.Contains(string(public), "owner-a") || strings.Contains(string(public), q.SnapshotRoot) {
		t.Fatal("report leaked private data")
	}
	request.Output = filepath.Join(dir, "selectors.json")
	raw, _ = json.Marshal(request)
	os.WriteFile(path, raw, 0600)
	r, e = RunSourceAudit(context.Background(), []string{"export-selectors", "--request", path})
	if e != nil || !r.OK || r.Selection == nil || r.Activated {
		t.Fatal("export command", e)
	}
	for _, body := range []string{string(raw[:len(raw)-1]) + `,"owner_id":"owner-b"}`, `{"source_revision":"wrong","owner_id":"owner-a"}`, `{"unknown":true}`} {
		os.WriteFile(path, []byte(body), 0600)
		if failed, err := RunSourceAudit(context.Background(), []string{"inspect", "--request", path}); err != ErrSourceBusiness || failed.FailurePhase != "audit_request_or_output" || failed.State != "unconfirmed" || failed.OK {
			t.Fatal("invalid request", err, failed.FailurePhase)
		}
	}
	os.WriteFile(path, raw, 0600)
	os.Chmod(path, 0644)
	if _, e = RunSourceAudit(context.Background(), []string{"inspect", "--request", path}); e == nil {
		t.Fatal("public request accepted")
	}
}

func TestSourceAuditIncompleteWalkLeavesNoOutput(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	sourceSQL(t, db, `UPDATE video_editor_tasks SET kind='future_professional_task' WHERE id='task-render'`)
	q = freezeFixture(t, q, db)
	root := filepath.Dir(q.SnapshotRoot)
	os.Chmod(root, 0700)
	dir := filepath.Join(root, "output")
	os.Mkdir(dir, 0700)
	output := filepath.Join(dir, "plan.json")
	if _, err := ExportSourceBusinessSelection(context.Background(), q, "owner-a", output); err == nil {
		t.Fatal("incomplete plan published")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatal("partial plan exists")
	}
}
func TestSourceAuditConcurrentOwnersCannotReplaceEachOther(t *testing.T) {
	q, db := sourceFixture(t)
	completeVideoRows(t, db)
	q = freezeFixture(t, q, db)
	root := filepath.Dir(q.SnapshotRoot)
	os.Chmod(root, 0700)
	dir := filepath.Join(root, "output")
	os.Mkdir(dir, 0700)
	output := filepath.Join(dir, "plan.json")
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, owner := range []string{"owner-a", "owner-b"} {
		wg.Add(1)
		go func(owner string) {
			defer wg.Done()
			<-start
			_, err := ExportSourceBusinessSelection(context.Background(), q, owner, output)
			results <- err
		}(owner)
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("conflicting concurrent publication", successes)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var file selectionFile
	if json.Unmarshal(raw, &file) != nil || !file.Summary.SourceAttested || !file.Summary.DatabaseReferencesComplete {
		t.Fatal("partial concurrent plan")
	}
}
