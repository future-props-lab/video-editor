package projectassets

import (
	"context"
	"os"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type OwnedMedia interface {
	Plan() (MediaPlan, error)
	Issue(context.Context, func(context.Context) error) (MediaPlan, error)
	Check(context.Context, func(context.Context) error) error
	Receipt(MediaObservation) ([]byte, error)
	RejectUnissued(context.Context, []byte) error
}
type MediaRenderer interface {
	Ready() error
	Process(context.Context, MediaDescriptor, *os.File, map[string]*os.File) (MediaResult, error)
}
type MediaDelivery interface {
	Ready() error
	RecordMedia(context.Context, []byte) error
	DeliverMedia(context.Context, []byte, func(context.Context) error) error
}
type MediaManagerConfig struct {
	Renderer      MediaRenderer
	Originals     OriginalReader
	Delivery      MediaDelivery
	Artifacts     *MediaArtifacts
	Journal       *ProjectAssetJournal
	TemporaryRoot string
	Parallel      int
}
type mediaJob struct {
	plan         MediaPlan
	cancel       context.CancelFunc
	done         chan struct{}
	problem      error
	custodySHA   string
	custodyProof []byte
}
type MediaManager struct {
	config     MediaManagerConfig
	temporary  *privatefile.Directory
	slots      chan struct{}
	mu         sync.Mutex
	closed     bool
	paused     bool
	recovering bool
	stopping   bool
	delivering map[string]chan struct{}
	jobs       map[string]*mediaJob
}
