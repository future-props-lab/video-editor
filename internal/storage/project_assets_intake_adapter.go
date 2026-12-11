package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"

	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type ProjectIntakeControllerStore struct {
	Store       *ProjectAssetIntakes
	Publication *ProjectAssetPublication
	Originals   projectassets.OriginalReader
}
type liveIntakeAdapter struct {
	owned *OwnedProjectIntake
	ports ProjectIntakeControllerStore
}
type intakeRegistrationAdapter struct {
	registration *MediaRegistration
	ports        ProjectIntakeControllerStore
}

func (a ProjectIntakeControllerStore) ReserveIntake(ctx context.Context, owner, project string, input projectassets.IntakeInput, fresh func(context.Context) error) (projectassets.IntakePlan, projectassets.LiveIntake, error) {
	_, owned, err := a.Store.Reserve(ctx, owner, project, input, fresh)
	if err != nil {
		var commit *sqlite.CommitError
		if errors.As(err, &commit) {
			err = &projectassets.IntakeIssueUnknown{Cause: err}
		}
		return projectassets.IntakePlan{}, nil, err
	}
	var plan projectassets.IntakePlan
	if err = json.Unmarshal(owned.frozen, &plan); err != nil {
		return plan, nil, err
	}
	return plan, liveIntakeAdapter{owned, a}, nil
}
func (a ProjectIntakeControllerStore) RecordIntake(ctx context.Context, raw []byte) error {
	return a.Store.Observe(ctx, raw)
}
func (a ProjectIntakeControllerStore) RestoreIntakeRegistration(ctx context.Context, raw []byte) error {
	return a.Store.RestoreRegistration(ctx, raw, a.Publication, a.Originals)
}
func (a liveIntakeAdapter) Issue(ctx context.Context, fresh func(context.Context) error) (projectassets.IntakePlan, error) {
	return a.owned.Issue(ctx, fresh)
}
func (a liveIntakeAdapter) Receipt(observation projectassets.IntakeObservation) ([]byte, error) {
	return a.owned.Receipt(observation)
}
func (a liveIntakeAdapter) RejectUnpublished(ctx context.Context, raw []byte) error {
	return a.owned.RejectUnpublished(ctx, raw, a.ports.Publication)
}
func (a liveIntakeAdapter) RegisterPlan(ctx context.Context, observation projectassets.IntakeObservation) (projectassets.IntakeRegistration, error) {
	registration, err := a.owned.PrepareRegistration(ctx, observation)
	if err != nil {
		return nil, err
	}
	return intakeRegistrationAdapter{registration, a.ports}, nil
}
func (a intakeRegistrationAdapter) Receipt() []byte { return a.registration.Receipt() }
func (a intakeRegistrationAdapter) Register(ctx context.Context, fresh func(context.Context) error) ([]projectassets.OwnedMedia, error) {
	handles, err := a.registration.Register(ctx, a.ports.Publication, a.ports.Originals, fresh)
	if err != nil {
		return nil, err
	}
	out := make([]projectassets.OwnedMedia, 0, len(handles))
	for _, handle := range handles {
		out = append(out, handle)
	}
	return out, nil
}
