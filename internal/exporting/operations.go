package exporting

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// OperationInput contains only the legacy HTTP payload and the route's fixed
// kind/asset. The provider plans it twice; clients cannot supply frozen work.
type OperationInput struct {
	Kind, AssetID string
	Body          json.RawMessage
}

func (c *Controller) CreateOperation(ctx context.Context, owner, project string, in OperationInput, fresh func(context.Context) error) (Task, error) {
	if in.Kind == "segment_export" && c.Segments == nil {
		return Task{}, fault.New(503, "video_render_unavailable", "分段发布端口未连接")
	}
	repo, ok := c.Repository.(interface {
		AdmitOperation(context.Context, string, string, OperationInput, func(context.Context) error) (Task, OwnedExport, error)
	})
	if !ok {
		return Task{}, fault.New(503, "video_render_unavailable", "本地专业任务未连接")
	}
	return c.create(ctx, owner, project, fresh, func() (Task, OwnedExport, error) { return repo.AdmitOperation(ctx, owner, project, in, fresh) })
}
func (r Request) MIME() string {
	if r.Transparent {
		return "video/quicktime"
	}
	if len(r.ImageBake) > 0 {
		return "image/png"
	}
	return "video/mp4"
}
func (s StageRequest) Kind() string {
	if s.MIME == "image/png" {
		return "image"
	}
	return "video"
}

var ErrExportRemoved = errors.New("export already removed with verified private receipt")
