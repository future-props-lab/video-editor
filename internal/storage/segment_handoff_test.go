package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

type observedSegmentRemote struct {
	stages, prepares, commits, queries int
	published                          bool
	available                          bool
	scope                              protocol.SegmentHandoff
}

type cancellingSegmentRemote struct {
	*observedSegmentRemote
	prepared chan struct{}
	aborts   int
}

func (r *cancellingSegmentRemote) Operation(ctx context.Context, owner, connection string, scope protocol.SegmentHandoff, operation string) (exporting.SegmentHandoffReceipt, error) {
	if operation == "prepare" {
		r.prepares++
		close(r.prepared)
		<-ctx.Done()
		return exporting.SegmentHandoffReceipt{}, ctx.Err()
	}
	if operation == "abort" {
		r.aborts++
		return exporting.SegmentHandoffReceipt{State: "aborted"}, nil
	}
	return r.observedSegmentRemote.Operation(ctx, owner, connection, scope, operation)
}

func TestLiveSegmentCancellationAbortsBeforeCommitAndRetainsOriginals(t *testing.T) {
	s, c, _, _, project, _ := controllerFixture(t, true)
	seedNativeVideoTimeline(t, s, c, project)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	temporary, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temporary, 0700)
	c.Segments = VideoSegmentsPublisher{Repository: c.Publisher.Repository.(*VideoPublicationRepository), Stager: c.Publisher.Stager, Temporary: temporary}
	remote := &cancellingSegmentRemote{observedSegmentRemote: &observedSegmentRemote{}, prepared: make(chan struct{})}
	delivery := SegmentDeliveries{Store: s, Remote: remote}
	s.Targets = remote
	s.Handoffs = delivery
	c.Handoffs = delivery
	task, e := c.CreateOperation(ctx, "owner", project, exporting.OperationInput{Kind: "segment_export", Body: json.RawMessage(`{"expectedRevision":1,"requestId":"cancel-live-handoff","target":{"projectId":"visual-target"},"segments":[{"clipId":"a","name":"A"},{"clipId":"b","name":"B"}]}`)}, fresh)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-remote.prepared:
	case <-time.After(15 * time.Second):
		t.Fatal("prepare not reached")
	}
	if _, e = c.CancelExport(ctx, "owner", project, task.ID, fresh); e != nil {
		t.Fatal(e)
	}
	waitVideoExportIdle(t, c)
	task, e = s.ExportTask(ctx, "owner", project, task.ID)
	if e != nil || task.Status != "cancelled" {
		t.Fatal(task, e)
	}
	if remote.aborts != 1 || remote.commits != 0 {
		t.Fatal("wrong cancellation decision")
	}
	var state string
	s.db.QueryRow(`SELECT state FROM video_segment_deliveries WHERE task_id=?`, task.ID).Scan(&state)
	if state != "aborted" {
		t.Fatal(state)
	}
	if e = c.RecoverObserved(ctx); e != nil {
		t.Fatal(e)
	}
	if remote.aborts != 1 {
		t.Fatal("abort replayed")
	}
}

func (r *observedSegmentRemote) Plan(context.Context, string, json.RawMessage, func(context.Context) error) (exporting.SegmentDestination, error) {
	revision := int64(0)
	return exporting.SegmentDestination{Connection: "synthetic-connection", Target: protocol.SegmentTarget{Project: "visual-target", Expected: &revision}}, nil
}
func (r *observedSegmentRemote) Stage(ctx context.Context, owner, connection string, scope protocol.SegmentHandoff, manifest protocol.SegmentManifest, index int, file *os.File, fresh func(context.Context) error) error {
	r.stages++
	r.scope = scope
	if e := fresh(ctx); e != nil {
		return e
	}
	digest, e := manifest.Digest()
	if e != nil || digest != scope.ManifestSHA {
		return errors.New("bad manifest")
	}
	return nil
}
func (r *observedSegmentRemote) Operation(ctx context.Context, owner, connection string, scope protocol.SegmentHandoff, operation string) (exporting.SegmentHandoffReceipt, error) {
	switch operation {
	case "prepare":
		r.prepares++
		return exporting.SegmentHandoffReceipt{State: "prepared"}, nil
	case "commit":
		r.commits++
		r.published = true
		return exporting.SegmentHandoffReceipt{}, errors.New("synthetic lost acknowledgement")
	case "status":
		r.queries++
		if r.available && r.published {
			return exporting.SegmentHandoffReceipt{State: "published", Project: scope.Target.Project, Nodes: []string{"node-a", "node-b"}, Assets: []string{"visual-copy-a", "visual-copy-b"}}, nil
		}
	}
	return exporting.SegmentHandoffReceipt{}, errors.New("not confirmed")
}

func TestSegmentCommitUnknownQueriesOriginalReceiptWithoutReplayingWrites(t *testing.T) {
	s, c, _, renderer, project, _ := controllerFixture(t, true)
	seedNativeVideoTimeline(t, s, c, project)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	temporary, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temporary, 0700)
	publication := c.Publisher.Repository.(*VideoPublicationRepository)
	c.Segments = VideoSegmentsPublisher{Repository: publication, Stager: c.Publisher.Stager, Temporary: temporary}
	remote := &observedSegmentRemote{}
	delivery := SegmentDeliveries{Store: s, Remote: remote}
	s.Targets = remote
	s.Handoffs = delivery
	c.Handoffs = delivery
	input := exporting.OperationInput{Kind: "segment_export", Body: json.RawMessage(`{"expectedRevision":1,"requestId":"segments-unknown-commit","target":{"projectId":"visual-target"},"segments":[{"clipId":"a","name":"A&中文"},{"clipId":"b","name":"B"}]}`)}
	task, e := c.CreateOperation(ctx, "owner", project, input, fresh)
	if e != nil {
		t.Fatal(e)
	}
	waitVideoExportIdle(t, c)
	task, e = s.ExportTask(ctx, "owner", project, task.ID)
	if e != nil || task.Status != "running" {
		t.Fatal("unknown was invented as final", task, e)
	}
	if remote.stages != 2 || remote.prepares != 1 || remote.commits != 1 {
		t.Fatal("unexpected writes", remote)
	}
	if e = c.RecoverObserved(ctx); e == nil {
		t.Fatal("unconfirmed status accepted")
	}
	if remote.stages != 2 || remote.commits != 1 || renderer.calls.Load() != 1 {
		t.Fatal("recovery repeated execution")
	}
	remote.available = true
	if _, e = c.ReconcileTask(ctx, "owner", project, task.ID, fresh); e != nil {
		t.Fatal(e)
	}
	task, e = s.ExportTask(ctx, "owner", project, task.ID)
	if e != nil || task.Status != "completed" {
		t.Fatal(task, e)
	}
	var detail struct {
		Target   string `json:"targetProjectId"`
		Segments []struct {
			Asset    string `json:"assetId"`
			Download string `json:"downloadAssetId"`
			Node     string `json:"nodeId"`
		}
	}
	if json.Unmarshal(task.Detail, &detail) != nil || detail.Target != "visual-target" || len(detail.Segments) != 2 || detail.Segments[0].Asset != "visual-copy-a" || detail.Segments[0].Node != "node-a" || detail.Segments[0].Download == "" {
		t.Fatal(string(task.Detail))
	}
	bundle, e := (SegmentBundles{Projects: s.Projects, Publications: publication, Originals: s.originals.(*assets.Store), Temporary: temporary}).Download(ctx, "owner", project, task.ID, fresh)
	if e != nil {
		t.Fatal("source ZIP lost copied identities", e)
	}
	bundle.Close()
	os.Remove(bundle.Name())
	if e = c.RecoverObserved(ctx); e != nil {
		t.Fatal(e)
	}
	if remote.stages != 2 || remote.prepares != 1 || remote.commits != 1 || renderer.calls.Load() != 1 {
		t.Fatal("completed recovery repeated writes")
	}
	replay, e := c.CreateOperation(ctx, "owner", project, input, fresh)
	if e != nil || replay.ID != task.ID {
		t.Fatal("replay identity", e)
	}
}
