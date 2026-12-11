package exporting

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"os"
)

type SegmentDestination struct {
	Target     protocol.SegmentTarget `json:"target"`
	Connection string                 `json:"connection_id"`
}
type SegmentHandoffReceipt struct {
	State   string   `json:"state"`
	Project string   `json:"project_id,omitempty"`
	Nodes   []string `json:"node_ids,omitempty"`
	Assets  []string `json:"asset_ids,omitempty"`
}
type SegmentTargetPlanner interface {
	Plan(context.Context, string, json.RawMessage, func(context.Context) error) (SegmentDestination, error)
}
type SegmentRemote interface {
	SegmentTargetPlanner
	Stage(context.Context, string, string, protocol.SegmentHandoff, protocol.SegmentManifest, int, *os.File, func(context.Context) error) error
	Operation(context.Context, string, string, protocol.SegmentHandoff, string) (SegmentHandoffReceipt, error)
}
type SegmentHandoffs interface {
	Deliver(context.Context, string, string, string, Request, []PublishedSegment, func(context.Context) error) (*SegmentHandoffReceipt, error)
	Reconcile(context.Context, string, string, string, Request, []PublishedSegment) (*SegmentHandoffReceipt, error)
}

var ErrSegmentAborted = errors.New("visual segment cancellation confirmed")
