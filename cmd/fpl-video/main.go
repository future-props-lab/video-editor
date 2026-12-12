package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assetapi"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/packages/go/embedded"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/compositor"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/future-props-lab/video-editor/internal/httpapi"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/future-props-lab/video-editor/internal/schema"
	"github.com/future-props-lab/video-editor/internal/segmenthandoff"
	"github.com/future-props-lab/video-editor/internal/snapshotting"
	"github.com/future-props-lab/video-editor/internal/storage"
	timelinecase "github.com/future-props-lab/video-editor/internal/usecase/timeline"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func definition() apphost.Definition {
	return apphost.Definition{DisplayName: "视频剪辑工坊", HomePath: "/apps/video-editor", Embedded: embedded.Provider{}, ApplicationID: "dsh-video-editor", Version: "0.6.0-dev", Port: 9362, Editors: true, Upgrade: schema.Upgrade, Initialize: schema.Initialize, Open: func(ctx context.Context, runtime apphost.Runtime) (http.Handler, func() error, error) {
		db, err := schema.Open(ctx, runtime.Root, "video")
		if err != nil {
			return nil, nil, err
		}
		filesDB, err := schema.Open(ctx, runtime.Root, "assets")
		if err != nil {
			db.Close()
			return nil, nil, err
		}
		renderDB, err := schema.Open(ctx, runtime.Root, "rendering")
		if err != nil {
			filesDB.Close()
			db.Close()
			return nil, nil, err
		}
		var legacy *projectassets.SourceMedia
		cleanup := func() error { return errors.Join(legacy.Close(), renderDB.Close(), filesDB.Close(), db.Close()) }
		if _, e := os.Lstat(filepath.Join(runtime.Root, "source-video-media.json")); e == nil {
			raw, e := privatefile.Read(filepath.Join(runtime.Root, "application-source-publication.json"), 64<<20)
			var p publication.Provider
			if e != nil || json.Unmarshal(raw, &p) != nil {
				cleanup()
				return nil, nil, fmt.Errorf("历史媒体应用范围未确认")
			}
			legacy, e = projectassets.OpenSourceMedia(ctx, runtime.Root, p)
			if e != nil {
				cleanup()
				return nil, nil, e
			}
		} else if !os.IsNotExist(e) {
			cleanup()
			return nil, nil, e
		}
		exportScopes := project.NewExportReferenceScopes()
		policy := project.ReferencePolicy{Exports: exportScopes}
		files, err := assets.New(ctx, filesDB, filepath.Join(runtime.Root, "assets"), assets.PolicyDeclaration{Service: "video", Policy: policy})
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		files, err = configureSourceOriginals(ctx, runtime, filesDB, files)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		refs, err := retention.NewWithPolicy(db, files, "video_reference_mutations", "video", policy)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := refs.RecoverExclusive(ctx); err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := refs.ResumePending(ctx); err != nil {
			cleanup()
			return nil, nil, err
		}
		store := storage.NewProjects(db, refs, files)
		assetSources, err := storage.NewProjectAssetSources(ctx, filesDB)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		exportStore := storage.NewVideoExportStore(store, exportScopes, files)
		publication, err := storage.NewVideoPublicationRepository(ctx, filesDB)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		journal, err := exporting.NewFileJournal(filepath.Join(runtime.Root, "rendering"))
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		engine := exporting.NewEngine(exporting.Config{Python: os.Getenv("FPL_VIDEO_ENGINE_PYTHON"), Script: os.Getenv("FPL_VIDEO_EXPORT_ENGINE_SCRIPT"), Staging: filepath.Join(runtime.Root, "rendering"), ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")}, files)
		exports := exporting.NewController(exportStore, engine, exporting.Publisher{Stager: exporting.CoreOriginalStager{Store: files}, Repository: publication}, journal)
		visualConnection, e := segmenthandoff.New(filepath.Join(runtime.Root, "rendering"), runtime.Origin)
		if e != nil {
			journal.Close()
			cleanup()
			return nil, nil, e
		}
		deliveries := storage.SegmentDeliveries{Store: exportStore, Remote: visualConnection}
		exportStore.Targets = visualConnection
		exportStore.Handoffs = deliveries
		exports.Handoffs = deliveries
		if err := exports.RecoverObserved(ctx); err != nil && !onlyUnknownExportOutcomes(err) {
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		mediaRuntime, err := projectassets.PrepareMediaRuntime(ctx, filepath.Join(runtime.Root, "rendering"))
		if err != nil {
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		assetIntakes := storage.NewProjectAssetIntakes(store)
		assetPublication, err := storage.NewProjectAssetPublication(ctx, filesDB)
		if err != nil {
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		mediaEngine := projectassets.NewMediaEngine(projectassets.MediaConfig{Python: os.Getenv("FPL_VIDEO_ENGINE_PYTHON"), Script: os.Getenv("FPL_VIDEO_MEDIA_ENGINE_SCRIPT"), ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"), Staging: mediaRuntime.Engine})
		media, err := projectassets.NewMediaManager(projectassets.MediaManagerConfig{Renderer: mediaEngine, Originals: files, Delivery: storage.ProjectMediaDelivery{Store: assetIntakes, Files: mediaRuntime.Artifacts}, Artifacts: mediaRuntime.Artifacts, Journal: mediaRuntime.Journal, TemporaryRoot: mediaRuntime.Temporary})
		if err != nil {
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		assetController := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{Retries: assetIntakes, Repository: storage.ProjectIntakeControllerStore{Store: assetIntakes, Publication: assetPublication, Originals: files}, Publication: assetPublication, Originals: files, Stager: projectassets.CoreOriginalPreparer{Store: files}, Journal: mediaRuntime.Journal, Media: media})
		if err = assetController.Recover(ctx); err != nil && !projectassets.MediaUnconfirmed(err) {
			media.Close()
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, err
		}

		if e := exports.RecoverObserved(ctx); e != nil && !onlyUnknownExportOutcomes(e) {
			media.Close()
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, e
		}
		exportStore.RequireOutputMedia = true
		exports.BeforeSettlement = func(ctx context.Context, owner, project, task string, published exporting.PublishedFile, output exporting.Output, check func(context.Context) error) error {
			if e := exportStore.PrepareOutputMedia(ctx, owner, project, task, published, output, check); e != nil {
				return e
			}
			if _, e := assetController.Retry(ctx, owner, project, published.ID, check); e != nil {
				return e
			}
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				ready, e := exportStore.OutputMediaReady(ctx, project, published.ID)
				if e != nil {
					return e
				}
				if ready {
					return exportStore.PlaceBakeOutput(ctx, owner, project, task, published.ID, check)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
				}
			}
		}

		exports.Segments = storage.VideoSegmentsPublisher{Repository: publication, Stager: exporting.CoreOriginalStager{Store: files}, Temporary: mediaRuntime.Temporary}
		snapshotStore := storage.Snapshots{Projects: store, Originals: files, Temporary: mediaRuntime.Temporary}
		if err = snapshotStore.Recover(ctx); err != nil {
			media.Close()
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		snapshotOps := snapshotting.New(snapshotStore)
		projectRemovals := storage.ProjectRemovals{Projects: store, Originals: files}
		if err = projectRemovals.Recover(ctx); err != nil {
			media.Close()
			mediaRuntime.Close()
			journal.Close()
			cleanup()
			return nil, nil, err
		}
		workers, cancel := context.WithCancel(context.Background())
		var group sync.WaitGroup
		group.Go(func() { refs.Run(workers) })
		group.Go(func() { files.RunCleanup(workers) })
		closeApp := func() error {
			drain, stopDrain := context.WithTimeout(context.Background(), 45*time.Second)
			defer stopDrain()
			exportErr := exports.PauseAndDrain(drain)
			assetErr := assetController.PauseAndDrain(drain)
			snapshotErr := snapshotOps.PauseAndDrain(drain)
			if err := errors.Join(exportErr, assetErr, snapshotErr); err != nil {
				return err // Live workers still own their stores and evidence.
			}
			cancel()
			group.Wait()
			return errors.Join(media.Close(), mediaRuntime.Close(), journal.Close(), cleanup())
		}
		checks := storage.StopChecks{Business: db, Files: filesDB, Rendering: renderDB, References: refs}
		runtime.Editors.Configure(httpapi.EditorFlush, func(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
			defer exports.Resume() // The editor barrier controls explicit resume.
			defer assetController.Resume()
			defer snapshotOps.Resume()
			exportErr := exports.PauseAndDrain(ctx)
			assetErr := assetController.PauseAndDrain(ctx)
			snapshotErr := snapshotOps.PauseAndDrain(ctx)
			if err := errors.Join(exportErr, assetErr, snapshotErr); err != nil {
				return nil, err
			}
			return checks.Blockers(ctx)
		})
		mux := http.NewServeMux()
		(httpapi.VisualConnection{Client: visualConnection}).Install(mux)
		(httpapi.Projects{Service: project.Service{Repository: store}, Remover: projectRemovals}).Install(mux)
		(httpapi.FileBrowser{Store: store}).Install(mux)
		(httpapi.ProjectFolder{Folders: files}).Install(mux)
		frameEngine := compositor.New(os.Getenv("FPL_VIDEO_ENGINE_PYTHON"), os.Getenv("FPL_VIDEO_ENGINE_SCRIPT"), filepath.Join(runtime.Root, "rendering"), os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"), files)
		(httpapi.Reads{Records: store, Renderer: frameEngine}).Install(mux)
		(httpapi.Analysis{Records: store, Media: store, Renderer: frameEngine}).Install(mux)
		(httpapi.VideoExports{Records: store, Submitter: exports, Canceller: exports, Remover: storage.ProjectAssetChanges{Projects: store, Originals: files}}).Install(mux)
		(httpapi.ProjectTaskReads{Records: store}).Install(mux)
		(httpapi.ProfessionalTasks{Records: store, Controller: exports, Downloads: storage.SegmentBundles{Projects: store, Publications: publication, Originals: files, Temporary: mediaRuntime.Temporary}}).Install(mux)
		(httpapi.PreviewRenders{Records: store, Controller: exports, Cache: journal}).Install(mux)
		(httpapi.ProjectSnapshots{Operations: snapshotOps, Media: assetController, Temporary: mediaRuntime.Temporary}).Install(mux)
		(httpapi.ProjectAssets{Changes: storage.ProjectAssetChanges{Projects: store, Originals: files}, Sources: assetSources, Submitter: assetController, Retry: assetController, Records: store, UploadTemporaryRoot: mediaRuntime.Temporary, Variants: storage.ProjectAssetVariants{Legacy: legacy, SourceOriginals: sourceassets.SourceOriginalBindings{DB: filesDB, Application: "dsh-video-editor", Service: "video"}, Store: assetIntakes, Originals: files, Artifacts: mediaRuntime.Artifacts, Journal: mediaRuntime.Journal}}).Install(mux)
		(httpapi.Timeline{Service: timelinecase.Service{Repository: store, Media: store, Merges: store}}).Install(mux)
		(assetapi.Library{Store: files}).Install(mux)
		(assetapi.Content{Store: files, Renderer: mediarender.FromEnvironment(os.Getenv)}).Install(mux)
		frameExtractor := projectassets.NewFrameExtractor(os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"), mediaRuntime.Temporary, files)
		(httpapi.AssetFrames{Extractor: frameExtractor}).Install(mux)
		if err := httpapi.InstallAssistantOperations(mux, runtime.Peers); err != nil {
			return nil, nil, errors.Join(err, closeApp())
		}
		return httpapi.ProjectAccess(mux, store), closeApp, nil
	}}
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := apphost.Run(ctx, os.Args[1:], definition()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
