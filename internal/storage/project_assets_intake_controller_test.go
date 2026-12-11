package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func intakeControllerFixture(t *testing.T) (*ProjectAssetIntakes, *OwnedProjectMedia, *projectassets.IntakeController, *projectassets.MediaManager, countedMediaConfig) {
	t.Helper()
	s, h, media, fixture := mediaManagerFixture(t)
	raw, err := h.Receipt(projectassets.MediaObservation{Status: "cancelled", Result: projectassets.MediaResult{Variants: map[string]projectassets.DerivedFile{}}, Problem: "fixture's prior admission not started"})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.RejectUnissued(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	files := fixture.config.Originals.(*assets.Store)
	controller := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{Repository: ProjectIntakeControllerStore{Store: s, Publication: fixture.publication, Originals: files}, Publication: fixture.publication, Originals: files, Stager: projectassets.CoreOriginalPreparer{Store: files}, Journal: fixture.config.Journal, Media: media})
	return s, h, controller, media, fixture
}
func sourceForNativeUpload(t *testing.T, h *OwnedProjectMedia, files projectassets.OriginalReader) (*os.File, contracts.OriginalDescription, []byte) {
	t.Helper()
	file, _, err := files.Content(context.Background(), h.plan.Owner, h.plan.Descriptor.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	body, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	d := contracts.OriginalDescription{Filename: "中文新图.png", MIMEType: "image/png", ByteSize: int64(len(body)), ContentSHA256: hex.EncodeToString(sum[:])}
	return file, d, body
}
func waitImportedAssets(t *testing.T, s *ProjectAssetIntakes, m *projectassets.MediaManager, owner, project string, originals []projectassets.Original) {
	t.Helper()
	for _, original := range originals {
		var id string
		if err := s.db.QueryRow(`SELECT task_id FROM video_media_dispatches WHERE owner_user_id=? AND project_id=? AND asset_id=?`, owner, project, original.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := m.Wait(ctx, owner, project, id)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
}
func TestActualIntakeControllerUploadAndCopyPublishIndependentOriginalsAndMedia(t *testing.T) {
	s, h, controller, media, fixture := intakeControllerFixture(t)
	files := fixture.config.Originals.(*assets.Store)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	source, description, body := sourceForNativeUpload(t, h, files)
	uploaded, err := controller.Upload(ctx, h.plan.Owner, h.plan.Project, description, source, fresh)
	if err != nil || len(uploaded) != 1 {
		t.Fatal(uploaded, err)
	}
	if uploaded[0].DisplayName != "中文新图" {
		t.Fatal("upload label differs from Source", uploaded[0])
	}
	waitImportedAssets(t, s, media, h.plan.Owner, h.plan.Project, uploaded)
	sourceIDs := []string{}
	for _, name := range []string{"source-b", "source-a"} {
		file, err := files.UploadLibrary(ctx, h.plan.Owner, assets.Upload{RequestID: name, Filename: name + ".png", MIME: "image/png", Data: body, MaxBytes: 200 << 20})
		if err != nil {
			t.Fatal(err)
		}
		sourceIDs = append(sourceIDs, file.ID)
	}
	copied, err := controller.Copy(ctx, h.plan.Owner, h.plan.Project, projectassets.CopyQuery{IDs: sourceIDs}, fresh)
	if err != nil || len(copied) != 2 {
		t.Fatal(copied, err)
	}
	waitImportedAssets(t, s, media, h.plan.Owner, h.plan.Project, copied)
	if fixture.renderer.calls.Load() != 3 {
		t.Fatal("native media execution count", fixture.renderer.calls.Load())
	}
	seen := map[string]bool{}
	for _, original := range append(uploaded, copied...) {
		if seen[original.ID] || original.ID == h.plan.Descriptor.AssetID || original.ID == sourceIDs[0] || original.ID == sourceIDs[1] {
			t.Fatal("copy reused original identity", original)
		}
		seen[original.ID] = true
		file, record, err := files.Content(ctx, h.plan.Owner, original.ID)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := io.ReadAll(file)
		file.Close()
		if err != nil || string(actual) != string(body) || record.VideoProjectID.String != h.plan.Project {
			t.Fatal(original, record, err)
		}
	}
	if _, err = controller.Copy(ctx, h.plan.Owner, h.plan.Project, projectassets.CopyQuery{IDs: []string{uploaded[0].ID}}, fresh); err == nil {
		t.Fatal("already scoped Video source accepted")
	}
	var pending int
	if err = s.db.QueryRow(`SELECT count(*) FROM video_asset_intakes WHERE state='pending'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("known rejection blocked future stop", pending, err)
	}
	if err = controller.PauseAndDrain(ctx); err != nil {
		t.Fatal(err)
	}
}

type gatedOriginalPreparer struct {
	actual  projectassets.OriginalPreparer
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gatedOriginalPreparer) Prepare(ctx context.Context, input projectassets.OriginalPreparation, source *os.File) (projectassets.OriginalLease, error) {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.release:
		return g.actual.Prepare(ctx, input, source)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func TestActualIntakeDisconnectionDoesNotCancelAdmittedWriteButStopDoes(t *testing.T) {
	for _, mode := range []string{"browser-disconnected", "explicit-stop"} {
		t.Run(mode, func(t *testing.T) {
			s, h, _, media, fixture := intakeControllerFixture(t)
			files := fixture.config.Originals.(*assets.Store)
			gate := &gatedOriginalPreparer{actual: projectassets.CoreOriginalPreparer{Store: files}, entered: make(chan struct{}), release: make(chan struct{})}
			controller := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{Repository: ProjectIntakeControllerStore{Store: s, Publication: fixture.publication, Originals: files}, Publication: fixture.publication, Originals: files, Stager: gate, Journal: fixture.config.Journal, Media: media})
			source, d, _ := sourceForNativeUpload(t, h, files)
			request, cancelRequest := context.WithCancel(context.Background())
			defer cancelRequest()
			type response struct {
				items []projectassets.Original
				err   error
			}
			done := make(chan response, 1)
			go func() {
				items, err := controller.Upload(request, h.plan.Owner, h.plan.Project, d, source, func(context.Context) error { return nil })
				done <- response{items, err}
			}()
			select {
			case <-gate.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("original preparation not entered")
			}
			cancelRequest()
			if mode == "explicit-stop" {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := controller.PauseAndDrain(ctx)
				cancel()
				if err != nil {
					t.Fatal(err)
				}
			} else {
				close(gate.release)
			}
			select {
			case result := <-done:
				if mode == "explicit-stop" {
					if !errors.Is(result.err, context.Canceled) {
						t.Fatal(result.err)
					}
				} else {
					if result.err != nil || len(result.items) != 1 {
						t.Fatal(result)
					}
					waitImportedAssets(t, s, media, h.plan.Owner, h.plan.Project, result.items)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("admitted write did not settle")
			}
			var pending int
			if err := s.db.QueryRow(`SELECT count(*) FROM video_asset_intakes WHERE state='pending'`).Scan(&pending); err != nil || pending != 0 {
				t.Fatal(pending, err)
			}
		})
	}
}
