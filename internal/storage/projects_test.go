package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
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
	updated, err := service.Patch(ctx, "owner", created.ID, patch)
	if err != nil || updated.Revision != 1 {
		t.Fatal(err)
	}
	if _, err := service.Patch(ctx, "owner", created.ID, patch); err == nil {
		t.Fatal("stale project overwrite")
	}
	if _, err := service.Patch(ctx, "other", created.ID, patch); err == nil {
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
