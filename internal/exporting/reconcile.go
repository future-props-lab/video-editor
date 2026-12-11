package exporting

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ReconcileTask is explicit, owned and read-only at the remote destination.
// It delivers an already published receipt; it cannot acquire an executor.
func (c *Controller) ReconcileTask(ctx context.Context, owner, project, id string, fresh func(context.Context) error) (Task, error) {
	if fresh == nil {
		return Task{}, fault.New(403, "forbidden", "需要当前账号核对授权")
	}
	if err := fresh(ctx); err != nil {
		return Task{}, err
	}
	task, err := c.Repository.ExportTask(ctx, owner, project, id)
	if err != nil {
		return task, err
	}
	if task.Kind != "segment_export" {
		return task, fault.New(404, "not_found", "分段任务不存在")
	}
	c.mu.Lock()
	active := c.jobs[id] != nil
	c.mu.Unlock()
	if active || task.Status == "completed" || task.Status == "cancelled" || task.Status == "failed" {
		return task, nil
	}
	reader, ok := c.Journal.(interface {
		ReadObservation(context.Context, string) ([]byte, error)
	})
	if !ok {
		return task, fault.New(503, "reconcile_unavailable", "当前私有回执读取不可用")
	}
	raw, err := reader.ReadObservation(ctx, id)
	if err != nil {
		return task, err
	}
	resolved, err := c.Repository.ReconcileExportObservation(ctx, raw, c.Publisher.Repository)
	if err != nil {
		return task, err
	}
	if err = fresh(ctx); err != nil {
		return task, err
	}
	if err = c.Journal.Save(ctx, id, resolved); err != nil {
		return task, err
	}
	return c.Repository.SettleObservedExport(ctx, resolved, c.Publisher.Repository)
}
