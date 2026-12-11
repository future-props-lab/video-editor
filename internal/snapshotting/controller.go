// Package snapshotting owns bounded archive operations and their stop barrier.
package snapshotting

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/project"
	"os"
	"sync"
	"time"
)

type Repository interface {
	Export(context.Context, string, string, func(context.Context) error) (*os.File, string, error)
	Import(context.Context, string, *os.File, func(context.Context) error) (project.SnapshotImport, error)
}
type Controller struct {
	Repository Repository
	mu         sync.Mutex
	paused     bool
	jobs       map[*job]bool
	changed    chan struct{}
}
type job struct{ cancel context.CancelFunc }

func New(repository Repository) *Controller {
	return &Controller{Repository: repository, jobs: map[*job]bool{}, changed: make(chan struct{})}
}
func (c *Controller) notify() { close(c.changed); c.changed = make(chan struct{}) }
func (c *Controller) begin(parent context.Context, owned bool) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.paused {
		return nil, nil, fault.New(409, "snapshot_stopping", "工程包服务正在停止")
	}
	if len(c.jobs) >= 2 {
		return nil, nil, fault.New(429, "video_snapshot_busy", "工程包任务繁忙")
	}
	if owned {
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	j := &job{cancel}
	c.jobs[j] = true
	c.notify()
	return ctx, func() { cancel(); c.mu.Lock(); delete(c.jobs, j); c.notify(); c.mu.Unlock() }, nil
}
func (c *Controller) Export(ctx context.Context, owner, id string, fresh func(context.Context) error) (*os.File, string, error) {
	ctx, done, err := c.begin(ctx, false)
	if err != nil {
		return nil, "", err
	}
	defer done()
	return c.Repository.Export(ctx, owner, id, fresh)
}
func (c *Controller) Import(ctx context.Context, owner string, input *os.File, fresh func(context.Context) error) (project.SnapshotImport, error) {
	ctx, done, err := c.begin(ctx, true)
	if err != nil {
		return project.SnapshotImport{}, err
	}
	defer done()
	return c.Repository.Import(ctx, owner, input, fresh)
}
func (c *Controller) PauseAndDrain(ctx context.Context) error {
	c.mu.Lock()
	c.paused = true
	for j := range c.jobs {
		j.cancel()
	}
	c.notify()
	for len(c.jobs) > 0 {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
		c.mu.Lock()
	}
	c.mu.Unlock()
	return nil
}
func (c *Controller) Resume() { c.mu.Lock(); c.paused = false; c.notify(); c.mu.Unlock() }
