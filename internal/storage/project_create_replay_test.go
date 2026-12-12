package storage

import (
	"context"
	"sync"
	"testing"

	"github.com/future-props-lab/video-editor/internal/project"
)

func TestCreateRetriesPrepareProjectAndTimelineOnlyOnce(t *testing.T) {
	f, assets, _ := videoExportFixtureWithAssets(t)
	store := f.Projects
	service := project.Service{Repository: store}
	input := project.CreateInput{Title: "Concurrent"}
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			<-start
			got, err := service.Create(t.Context(), "owner", "same", input, context.Context.Err)
			if err != nil || got.ID == "" {
				t.Errorf("retry: %v", err)
			}
		})
	}
	close(start)
	group.Wait()
	// Aborted or orphaned preparations are duplicates even when every caller
	// receives the same project ID.
	var total, done int
	if err := store.db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE state='delivered') FROM video_reference_mutations`).Scan(&total, &done); err != nil || total != 2 || done != 2 {
		t.Fatalf("source rows=%d delivered=%d err=%v", total, done, err)
	}
	if err := assets.QueryRow(`SELECT count(*), count(*) FILTER (WHERE state='committed' AND committed_revision=0) FROM asset_reference_intents`).Scan(&total, &done); err != nil || total != 2 || done != 2 {
		t.Fatalf("asset intents=%d committed=%d err=%v", total, done, err)
	}
}
