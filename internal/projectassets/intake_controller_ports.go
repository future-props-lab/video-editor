package projectassets

import (
	"context"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type IntakeRegistration interface {
	Receipt() []byte
	Register(context.Context, func(context.Context) error) ([]OwnedMedia, error)
}
type LiveIntake interface {
	Issue(context.Context, func(context.Context) error) (IntakePlan, error)
	Receipt(IntakeObservation) ([]byte, error)
	RegisterPlan(context.Context, IntakeObservation) (IntakeRegistration, error)
	RejectUnpublished(context.Context, []byte) error
}
type IntakeRepository interface {
	ReserveIntake(context.Context, string, string, IntakeInput, func(context.Context) error) (IntakePlan, LiveIntake, error)
	RecordIntake(context.Context, []byte) error
	RestoreIntakeRegistration(context.Context, []byte) error
	RecoverIntakeRecord(context.Context, []byte, func(string, []byte) error) error
}
type OriginalPublication interface {
	Prior(context.Context, PublicationScope) ([]Original, error)
	Publish(context.Context, PublicationScope, []Candidate) ([]Original, bool, error)
}
type OriginalLease interface {
	Record() assets.Asset
	DiscardKnownRollback(context.Context) error
	Committed(context.Context) error
	Close() error
}
type OriginalPreparation struct {
	Owner, Project, RequestID string
	Description               contracts.OriginalDescription
}
type OriginalPreparer interface {
	Prepare(context.Context, OriginalPreparation, *os.File) (OriginalLease, error)
}
type CoreOriginalPreparer struct{ Store *assets.Store }
