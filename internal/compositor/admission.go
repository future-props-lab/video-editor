package compositor

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Editing can replace the preview before its old Python process has finished
// cancellation. Wait for those owned workers without starting more than two;
// obsolete HTTP requests leave the bounded queue as soon as they are cancelled.
func (e *Engine) acquireFrame(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release := func() { <-e.slots }
	select {
	case e.slots <- struct{}{}:
		return release, nil
	default:
	}
	select {
	case e.waiters <- struct{}{}:
		defer func() { <-e.waiters }()
	default:
		return nil, fault.New(429, "preview_busy", "精确预览繁忙，请稍后重试")
	}
	select {
	case e.slots <- struct{}{}:
		return release, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
