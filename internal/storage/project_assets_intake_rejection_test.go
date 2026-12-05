package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type unavailableAssetReceipt struct{}

func (unavailableAssetReceipt) Prior(context.Context, projectassets.PublicationScope) ([]projectassets.Original, error) {
	return nil, errors.New("receipt query unavailable")
}
func TestProjectAssetKnownRejectionSettlesSourceWithoutAdoptingUnknownPublication(t *testing.T) {
	store, filesDB, _ := videoExportFixtureWithAssets(t)
	project, _ := exportProject(t, store.Projects)
	ctx := context.Background()
	intakes := NewProjectAssetIntakes(store.Projects)
	input := projectassets.IntakeInput{Copy: &projectassets.CopyQuery{IDs: []string{"source"}}}
	_, h, err := intakes.Reserve(ctx, "owner", project.ID, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Issue(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Receipt(projectassets.IntakeObservation{Phase: "rejected", Problem: "准备原件前授权已撤销"})
	if err != nil {
		t.Fatal(err)
	}
	if err = intakes.Observe(ctx, raw); err == nil {
		t.Fatal("generic observation rejected source without transaction")
	}
	if err = h.RejectUnpublished(ctx, raw, unavailableAssetReceipt{}); err == nil {
		t.Fatal("unavailable prior query guessed no publication")
	}
	read, err := intakes.Get(ctx, "owner", project.ID, h.plan.ID)
	if err != nil || read.State != "pending" {
		t.Fatal(read, err)
	}
	publication, err := NewProjectAssetPublication(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = h.RejectUnpublished(ctx, raw, publication); err != nil {
			t.Fatal(err)
		}
	}
	read, err = intakes.Get(ctx, "owner", project.ID, h.plan.ID)
	if err != nil || read.State != "rejected" {
		t.Fatal(read, err)
	}
}
func TestProjectAssetPublishedOriginalCannotBecomeRejected(t *testing.T) {
	_, h, _, publication, _ := publishedNativeIntake(t)
	ctx := context.Background()
	raw, err := h.Receipt(projectassets.IntakeObservation{Phase: "rejected", Problem: "old callback"})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.RejectUnpublished(ctx, raw, publication); err == nil {
		t.Fatal("confirmed original was rejected")
	}
}
