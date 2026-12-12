package migration

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/maintenance/application"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/schema"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pausedRuntime(t *testing.T, parent string) string {
	t.Helper()
	root := filepath.Join(parent, "application")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if e := schema.Initialize(context.Background(), root); e != nil {
		t.Fatal(e)
	}
	for name, value := range map[string]any{
		"go-owner.json": map[string]any{"schema_version": 1, "application_id": "dsh-video-editor", "runtime": "go", "instance": "original-instance", "installation_bound": true},
		"identity.json": apphost.IdentityConfig{Origin: "http://127.0.0.1:19310", ID: "dsh-video-editor", Token: strings.Repeat("s", 43)},
		"go-installation.json": struct {
			Schema     int    `json:"schema_version"`
			CoreOrigin string `json:"core_origin"`
			protocol.InstallationBinding
		}{1, "http://127.0.0.1:19310", protocol.InstallationBinding{ApplicationID: "dsh-video-editor", ApplicationOrigin: "http://127.0.0.1:9362", AccountID: "owner-a", BridgeID: "original-bridge"}},
		".storage-paused": map[string]string{"reason": "source-import"},
	} {
		if e := privatefile.JSON(filepath.Join(root, name), value); e != nil {
			t.Fatal(e)
		}
	}
	return root
}
func TestRuntimeBusinessStagePreservesSourceAndReconcilesRetry(t *testing.T) {
	ctx := context.Background()
	q, db := sourceFixture(t)
	sourceProjects(t, db)
	q = freezeFixture(t, q, db)
	os.Chmod(filepath.Dir(q.Database.Path), 0500)
	t.Cleanup(func() { os.Chmod(filepath.Dir(q.Database.Path), 0700) })
	root := pausedRuntime(t, filepath.Dir(q.SnapshotRoot))
	before := sourceEvidence(t, q.Database.Path)
	r, e := application.Stage(ctx, runtimeContract(), q, root, "owner-a", validateRuntimeHistory)
	if e != nil || r.State != "business_staged" || r.Instance != "original-instance" {
		t.Fatal("stage", e)
	}
	if sourceEvidence(t, q.Database.Path) != before {
		t.Fatal("source changed")
	}
	if _, e = os.Stat(filepath.Join(root, "source-empty-business.db")); e != nil {
		t.Fatal("backup", e)
	}
	again, e := application.Stage(ctx, runtimeContract(), q, root, "owner-a", validateRuntimeHistory)
	if e != nil || again != r {
		t.Fatal("retry", e)
	}
	r.State = "preparing"
	if e = privatefile.JSON(filepath.Join(root, "source-business.json"), r); e != nil {
		t.Fatal(e)
	}
	again, e = application.Stage(ctx, runtimeContract(), q, root, "owner-a", validateRuntimeHistory)
	if e != nil || again.State != "business_staged" {
		t.Fatal("interrupted checkpoint", e)
	}
	if _, e = os.Stat(filepath.Join(root, ".storage-paused")); e != nil {
		t.Fatal("published early")
	}
	if _, e = application.Stage(ctx, runtimeContract(), q, root, "owner-b", validateRuntimeHistory); e == nil {
		t.Fatal("wrong owner adopted")
	}
	raw, _ := json.Marshal(again)
	if !strings.Contains(string(raw), q.Database.SHA256) {
		t.Fatal("lost source binding")
	}
}

func TestRuntimeRejectsAlteredExportCheckpointBeforeStaging(t *testing.T) {
	q, db := sourceFixture(t)
	sourceProjects(t, db)
	q = freezeFixture(t, q, db)
	base := filepath.Dir(q.SnapshotRoot)
	os.Chmod(base, 0700)
	requestDir := filepath.Join(base, "requests")
	os.Mkdir(requestDir, 0700)
	selection := filepath.Join(requestDir, "selection.json")
	receipt, e := ExportSourceBusinessSelection(context.Background(), q, "owner-a", selection)
	if e != nil {
		t.Fatal(e)
	}
	audit := sourcebusiness.AuditRequest{SourceRevision: SourceBusinessRevision, SnapshotRoot: q.SnapshotRoot, Manifest: sourcebusiness.AuditEvidence(q.Manifest), Database: sourcebusiness.AuditEvidence(q.Database), TempDir: q.TempDir, OwnerID: "owner-a"}
	auditPath := filepath.Join(requestDir, "audit.json")
	privatefile.JSON(auditPath, audit)
	root := pausedRuntime(t, base)
	request := RuntimeAssemblyRequest{AuditRequest: auditPath, ApplicationRoot: root, Selection: sourcebusiness.FileEvidence{Path: selection, Bytes: receipt.Bytes, SHA256: strings.Repeat("0", 64)}}
	path := filepath.Join(requestDir, "runtime.json")
	privatefile.JSON(path, request)
	report, e := RunSourceAudit(context.Background(), []string{"assemble-runtime", "--request", path})
	if e == nil || report.OK || report.FailurePhase != "selection_checkpoint" {
		t.Fatal("altered checkpoint admitted", report.FailurePhase, e)
	}
	if _, e = os.Lstat(filepath.Join(root, "source-business.json")); !os.IsNotExist(e) {
		t.Fatal("business staged from bad checkpoint")
	}
}
