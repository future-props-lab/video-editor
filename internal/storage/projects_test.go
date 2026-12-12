package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/future-props-lab/video-editor/internal/schema"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func fixture(t *testing.T) *Projects {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	if err := schema.Initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	db, err := schema.Open(ctx, root, "video")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	filesDB, err := schema.Open(ctx, root, "assets")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { filesDB.Close() })
	policy := project.ReferencePolicy{}
	files, err := assets.New(ctx, filesDB, filepath.Join(root, "assets"), assets.PolicyDeclaration{Service: "video", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := retention.NewWithPolicy(db, files, "video_reference_mutations", "video", policy)
	if err != nil {
		t.Fatal(err)
	}
	return NewProjects(db, refs, files)
}
func TestProjectAtomicCreateReplayCASAndOwnerIsolation(t *testing.T) {
	s := fixture(t)
	service := project.Service{Repository: s}
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	input := project.CreateInput{Title: " Native project "}
	created, err := service.Create(ctx, "owner", "once", input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Native project" || created.Status != "draft" {
		t.Fatal(created)
	}
	if again, err := service.Create(ctx, "owner", "once", input, fresh); err != nil || again.ID != created.ID {
		t.Fatal("create replay", err)
	}
	if _, err := service.Create(ctx, "owner", "once", project.CreateInput{Title: "changed"}, fresh); err == nil {
		t.Fatal("request accepted changed input")
	}
	if _, err := s.Get(ctx, "other", created.ID); err == nil {
		t.Fatal("cross owner read")
	}
	if list, err := s.List(ctx, "other"); err != nil || len(list) != 0 {
		t.Fatal("cross owner list", err)
	}
	timeline, err := s.Timeline(ctx, "owner", created.ID)
	var actualDocument, expectedDocument any
	json.Unmarshal(timeline.Document, &actualDocument)
	json.Unmarshal(project.DefaultTimeline(), &expectedDocument)
	if err != nil || timeline.Revision != 0 || !reflect.DeepEqual(actualDocument, expectedDocument) {
		t.Fatal("initial editable document", err)
	}
	expected := jsonio.Integer64(0)
	title := "Renamed"
	patch := project.PatchInput{Expected: &expected, Title: &title}
	updated, err := service.Patch(ctx, "owner", created.ID, patch, fresh)
	if err != nil || updated.Revision != 1 {
		t.Fatal(err)
	}
	if _, err := service.Patch(ctx, "owner", created.ID, patch, fresh); err == nil {
		t.Fatal("stale project overwrite")
	}
	if _, err := service.Patch(ctx, "other", created.ID, patch, fresh); err == nil {
		t.Fatal("cross owner mutation")
	}
	if _, err := service.Create(ctx, "owner", "revoked", input, func(context.Context) error { return errors.New("revoked") }); err == nil {
		t.Fatal("revoked authorization created project")
	}
	list, err := s.List(ctx, "owner")
	if err != nil || len(list) != 1 {
		t.Fatal("failed creation leaked business", err)
	}
}
func TestConcurrentProjectCreatePublishesOnlyOneProject(t *testing.T) {
	s := fixture(t)
	service := project.Service{Repository: s}
	ctx := context.Background()
	var group sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		group.Go(func() {
			out, err := service.Create(ctx, "owner", "concurrent", project.CreateInput{Title: "Concurrent"}, func(context.Context) error { return nil })
			if err != nil {
				t.Error(err)
				return
			}
			ids <- out.ID
		})
	}
	group.Wait()
	close(ids)
	first := ""
	for id := range ids {
		if first != "" && id != first {
			t.Fatal("different identity for same operation")
		}
		first = id
	}
	list, err := s.List(ctx, "owner")
	if err != nil || len(list) != 1 {
		t.Fatal("concurrent create duplicated business", err)
	}
}

func TestCreateReceiptAfterRevisionAndRemoval(t *testing.T) {
	ctx := t.Context()
	s := fixture(t)
	service := project.Service{Repository: s}
	fresh := func(context.Context) error { return nil }
	input := project.CreateInput{Title: "Original"}
	a, err := service.Create(ctx, "owner", "same", input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := service.Create(ctx, "other", "same", input, fresh)
	if err != nil || foreign.ID == a.ID {
		t.Fatal("shared request identity across owners", err)
	}
	expected := jsonio.Integer64(0)
	title := "Changed"
	updated, err := service.Patch(ctx, "owner", a.ID, project.PatchInput{Expected: &expected, Title: &title}, fresh)
	if err != nil || updated.Revision != 1 {
		t.Fatal("update", err)
	}
	b, err := service.Create(ctx, "owner", "same", input, fresh)
	if err != nil || b.ID != a.ID || b.Title != a.Title || b.Revision != 0 {
		t.Fatal("creation replay must remain the original receipt", err)
	}
	current, err := s.Get(ctx, "owner", a.ID)
	if err != nil || current.Title != title || current.Revision != 1 {
		t.Fatal("replay overwrote live state", err)
	}
	d := ProjectRemovals{Projects: s, Originals: s.Files.(*assets.Store)}
	if err = d.RemoveProject(ctx, "owner", a.ID, updated.Revision, fresh); err != nil {
		t.Fatal(err)
	}
	_, err = service.Create(ctx, "owner", "same", input, fresh)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 410 {
		t.Fatalf("deleted project returned as a successful creation: %v", err)
	}
	replayed, err := service.Create(ctx, "other", "same", input, fresh)
	if err != nil || replayed.ID != foreign.ID {
		t.Fatal("removal erased another owner's receipt", err)
	}
	input.Title = "Another"
	if _, err = service.Create(ctx, "owner", "same", input, fresh); !errors.As(err, &problem) || problem.Code != "idempotency_conflict" {
		t.Fatal("request no longer bound to its input", err)
	}
	if items, err := s.List(ctx, "owner"); err != nil || len(items) != 0 {
		t.Fatal("retry recreated project", err)
	}
}

func TestIgnoredInitialDocumentDoesNotPublishProject(t *testing.T) {
	s := fixture(t)
	if _, err := s.db.Exec("CREATE TRIGGER ignore_document BEFORE INSERT ON video_editor_timelines BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	input := project.CreateInput{Title: "Test"}
	if _, err := s.Create(t.Context(), "owner", "ignored", input, func(context.Context) error { return nil }); err == nil {
		t.Fatal("project published without its initial document")
	}
	if list, err := s.List(t.Context(), "owner"); err != nil || len(list) != 0 {
		t.Fatal("partial creation committed", err)
	}
}

func TestCreateRejectsMismatchedLegacyReceipt(t *testing.T) {
	s := fixture(t)
	ctx := t.Context()
	input := project.CreateInput{Title: "Original"}
	created, err := s.Create(ctx, "owner", "same", input, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE project_operation_receipts SET result='{"id":"foreign"}' WHERE owner_user_id=? AND resource_id=? AND request_id=?`, "owner", created.ID, "same"); err != nil {
		t.Fatal(err)
	}
	replayed, err := s.Create(ctx, "owner", "same", input, context.Context.Err)
	if err == nil || replayed.ID != "" {
		t.Fatalf("foreign receipt returned to caller: %q, %v", replayed.ID, err)
	}
	if items, err := s.List(ctx, "owner"); err != nil || len(items) != 1 || items[0].ID != created.ID {
		t.Fatal("invalid receipt altered live data", err)
	}
}

func TestCreateCannotReplayLegacyReceiptAfterDeletion(t *testing.T) {
	s := fixture(t)
	ctx := t.Context()
	input := project.CreateInput{Title: "Original"}
	created, err := s.Create(ctx, "owner", "same", input, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	d := ProjectRemovals{Projects: s, Originals: s.Files.(*assets.Store)}
	if err := d.RemoveProject(ctx, "owner", created.ID, created.Revision, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	// Older versions wrote a tombstone but kept the original creation result.
	raw, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE project_operation_receipts SET result=? WHERE owner_user_id=? AND resource_id=? AND request_id=?`, string(raw), "owner", created.ID, "same"); err != nil {
		t.Fatal(err)
	}
	replayed, err := s.Create(ctx, "owner", "same", input, context.Context.Err)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 410 || replayed.ID != "" {
		t.Fatalf("replayed a removed project: %q, %v", replayed.ID, err)
	}
}
