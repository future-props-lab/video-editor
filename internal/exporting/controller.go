package exporting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ExportJournal interface {
	OpenOutput(context.Context, string) (*os.File, error)
	Save(context.Context, string, []byte) error
	Walk(context.Context, func(string, []byte) error) error
}

// Controller owns only work admitted during this process. Request/window/plugin
// cancellation cannot cancel it. No startup scan ever renders or publishes.
type Controller struct {
	Handoffs         SegmentHandoffs
	Segments         SegmentPublications
	BeforeSettlement func(context.Context, string, string, string, PublishedFile, Output, func(context.Context) error) error
	Repository       ControllerRepository
	Engine           Renderer
	Publisher        Publisher
	Journal          ExportJournal
	AdmissionReady   func() error
	AdmissionLimit   int
	mu               sync.Mutex
	paused           bool
	admitting        int
	jobs             map[string]*exportJob
	changed          chan struct{}
	execution        chan struct{}
}
type exportJob struct {
	owner, project string
	cancel         context.CancelFunc
	done           chan struct{}
}

func NewController(repository ControllerRepository, engine Renderer, publisher Publisher, journal ExportJournal) *Controller {
	return &Controller{Repository: repository, Engine: engine, Publisher: publisher, Journal: journal, jobs: map[string]*exportJob{}, changed: make(chan struct{}), execution: make(chan struct{}, 1)}
}
func (c *Controller) notify() { close(c.changed); c.changed = make(chan struct{}) }
func (c *Controller) CreateExport(ctx context.Context, owner, project string, input CreateInput, fresh func(context.Context) error) (Task, error) {
	return c.create(ctx, owner, project, fresh, func() (Task, OwnedExport, error) {
		return c.Repository.AdmitOwnedExport(ctx, owner, project, input, fresh)
	})
}
func (c *Controller) create(ctx context.Context, owner, project string, fresh func(context.Context) error, admit func() (Task, OwnedExport, error)) (Task, error) {

	if c.Repository == nil || c.Engine == nil || c.Publisher.Repository == nil || c.Publisher.Stager == nil || c.Journal == nil {
		return Task{}, fault.New(503, "video_render_unavailable", "成片任务控制器与发布端口尚未连接")
	}
	if readiness, ok := c.Engine.(interface{ Ready() error }); ok {
		if err := readiness.Ready(); err != nil {
			return Task{}, err
		}
	}
	if c.AdmissionReady != nil {
		if err := c.AdmissionReady(); err != nil {
			return Task{}, err
		}
	}
	c.mu.Lock()
	limit := c.AdmissionLimit
	if limit == 0 {
		limit = 32
	}
	if c.admitting+len(c.jobs) >= limit {
		c.mu.Unlock()
		return Task{}, fault.New(429, "video_export_queue_full", "成片任务已满，请查询已有任务后再试")
	}
	if c.paused {
		c.mu.Unlock()
		return Task{}, fault.New(409, "video_render_stopping", "成片服务正在停止，请显式恢复后重试")
	}
	c.admitting++
	c.notify()
	c.mu.Unlock()
	task, owned, err := admit()
	c.mu.Lock()
	c.admitting--
	c.notify()
	if err != nil || owned == nil {
		c.mu.Unlock()
		return task, err
	}
	background, cancel := context.WithCancel(context.WithoutCancel(ctx))
	job := &exportJob{owner: owner, project: project, cancel: cancel, done: make(chan struct{})}
	c.jobs[task.ID] = job
	if c.paused {
		cancel()
	}
	c.notify()
	c.mu.Unlock()
	go func() {
		defer cancel()
		defer func() { c.mu.Lock(); delete(c.jobs, task.ID); close(job.done); c.notify(); c.mu.Unlock() }()
		c.run(background, task.ID, owner, project, owned, fresh)
	}()
	return task, nil
}
func (c *Controller) preserve(ctx context.Context, id string, owned OwnedExport, observation Observation) ([]byte, error) {
	raw, err := owned.Receipt(observation)
	if err != nil {
		return nil, err
	}
	// Durable private evidence precedes SQL acknowledgement. A database outage
	// cannot turn a confirmed movie/publication into a generic failed result.
	if err = c.Journal.Save(ctx, id, raw); err != nil {
		return nil, err
	}
	return raw, c.Repository.ObserveExport(ctx, raw)
}
func (c *Controller) finish(parent context.Context, id string, owned OwnedExport, observation Observation) {
	ctx := context.WithoutCancel(parent)
	raw, err := c.preserve(ctx, id, owned, observation)
	if err != nil {
		fault.Report(ctx, id, "保存导出回执", err)
		return
	}
	_, err = c.Repository.SettleObservedExport(ctx, raw, c.Publisher.Repository)
	if err != nil {
		fault.Report(ctx, id, "保存导出结果", err)
	} else {
		fault.Step(ctx, id, "导出回执已保存", "settled", "状态 "+observation.Phase)
	}
	if err == nil && observation.Phase == "completed" && !observation.Cache {
		if cleaner, ok := c.Journal.(interface {
			ConfirmCompleted(context.Context, string, Output) error
		}); ok {
			_ = cleaner.ConfirmCompleted(ctx, id, observation.Output)
		}
	}
}
func (c *Controller) run(ctx context.Context, id, owner, project string, owned OwnedExport, fresh func(context.Context) error) {
	evidenceCtx := context.WithoutCancel(ctx)
	fault.Step(ctx, id, "已创建导出任务", "admitted", "")
	if _, err := c.preserve(evidenceCtx, id, owned, Observation{Phase: "admitted"}); err != nil {
		fault.Report(ctx, id, "保存导出进度", err)
		return
	}
	output, err := c.Journal.OpenOutput(evidenceCtx, id)
	if err != nil {
		fault.Report(ctx, id, "准备导出原件", err)
		c.finish(ctx, id, owned, Observation{Phase: "failed", Problem: "私有导出原件准备失败"})
		return
	}
	defer output.Close()
	select {
	case c.execution <- struct{}{}:
		defer func() { <-c.execution }()
	case <-ctx.Done():
		c.finish(ctx, id, owned, Observation{Phase: "cancelled", Problem: "导出在执行前取消"})
		return
	}
	request, err := owned.Issue(ctx, fresh)
	if err != nil {
		fault.Report(ctx, id, "领取导出任务", err)
		phase := "unknown"
		message := "导出领取结果未确认，请查询原任务"
		var unknown *IssueOutcomeUnknown
		if !errors.As(err, &unknown) && errors.Is(err, context.Canceled) {
			phase = "cancelled"
			message = "导出已取消，尚未启动引擎"
		}
		c.finish(ctx, id, owned, Observation{Phase: phase, Problem: message})
		return
	}
	if _, err = c.preserve(evidenceCtx, id, owned, Observation{Phase: "issued"}); err != nil {
		fault.Report(ctx, id, "保存导出进度", err)
		return
	}
	if err = owned.Check(ctx, fresh); err != nil {
		c.finishBeforePublish(ctx, id, owned, Output{}, err)
		return
	}
	fault.Step(ctx, id, "开始渲染成片", "render", "")
	observed, err := c.Engine.Render(ctx, owner, project, request, output)
	if err != nil {
		c.finishBeforePublish(ctx, id, owned, observed, err)
		return
	}
	if observed.Partial || observed.Truncated || observed.ByteSize <= 0 || !json.Valid(observed.Probe) {
		c.finishBeforePublish(ctx, id, owned, observed, fmt.Errorf("renderer did not confirm a complete movie"))
		return
	}
	if _, err = c.preserve(evidenceCtx, id, owned, Observation{Phase: "rendered", Output: observed}); err != nil {
		fault.Report(ctx, id, "保存导出进度", err)
		return
	}
	if err = owned.Check(ctx, fresh); err != nil {
		c.finishBeforePublish(ctx, id, owned, observed, err)
		return
	}
	fault.Step(ctx, id, "成片已渲染并校验", "rendered", "")
	if request.Preview {
		c.finish(ctx, id, owned, Observation{Phase: "completed", Output: observed, Cache: true})
		return
	}
	if _, err = c.preserve(evidenceCtx, id, owned, Observation{Phase: "publishing", Output: observed}); err != nil {
		fault.Report(ctx, id, "保存导出进度", err)
		return
	}
	fault.Step(ctx, id, "开始发布导出文件", "publish", "")
	if len(request.Segments) > 0 {
		if c.Segments == nil {
			c.finishBeforePublish(ctx, id, owned, observed, fmt.Errorf("segment publisher unavailable"))
			return
		}
		published, err := c.Segments.PublishSegments(ctx, owner, project, id, request, observed, output, func(check context.Context) error { return owned.Check(check, fresh) })
		if len(published) > 0 {
			var handoff *SegmentHandoffReceipt
			if request.Destination != nil {
				if c.Handoffs == nil {
					return
				}
				handoff, err = c.Handoffs.Deliver(ctx, owner, project, id, request, published, func(check context.Context) error { return owned.Check(check, fresh) })
				if errors.Is(err, ErrSegmentAborted) {
					c.finish(ctx, id, owned, Observation{Phase: "cancelled", Output: observed, Problem: "视觉分段交接已取消，原件已保留"})
					return
				}
				if err != nil || handoff == nil {
					fault.Report(ctx, id, "交接视觉分段", err)
					return
				}
			}
			c.finish(ctx, id, owned, Observation{Phase: "completed", Output: observed, Segments: published, Handoff: handoff})
			return
		}
		if err != nil {
			var rollback *PublicationRollback
			var unsubmitted *PublicationNotSubmitted
			if errors.As(err, &rollback) || errors.As(err, &unsubmitted) {
				c.finishBeforePublish(ctx, id, owned, observed, err)
			} else {
				fault.Report(ctx, id, "分段发布待核对", err)
			}
		}
		return
	}
	scope := StageRequest{Owner: owner, Project: project, RequestID: strings.ReplaceAll(id, "-", ""), Filename: request.Filename, MIME: request.MIME(), SHA256: observed.SHA256, ByteSize: observed.ByteSize}
	published, err := c.Publisher.Publish(ctx, scope, output, func(checkCtx context.Context) error { return owned.Check(checkCtx, fresh) })
	if published.ID != "" {
		// Committed may report a remaining private cleanup problem. Its confirmed
		// publication identity is still a real result and must be settled as such.

		if request.PrepareMedia {
			if c.BeforeSettlement == nil {
				return
			}
			if err := c.BeforeSettlement(ctx, owner, project, id, published, observed, func(check context.Context) error { return owned.Check(check, fresh) }); err != nil {
				return
			}
		}
		c.finish(ctx, id, owned, Observation{Phase: "completed", Output: observed, Published: &published})
		return
	}
	if err != nil {
		var rollback *PublicationRollback
		var unsubmitted *PublicationNotSubmitted
		if errors.As(err, &rollback) || errors.As(err, &unsubmitted) {
			c.finishBeforePublish(ctx, id, owned, observed, err)
		} else {
			fault.Report(ctx, id, "成片发布待核对", err)
		}
		// An uncertain publication stays at publishing. Recovery may query Prior;
		// neither this process nor a restart repeats Publish or Render.
		return
	}
}
func (c *Controller) finishBeforePublish(ctx context.Context, id string, owned OwnedExport, output Output, err error) {
	fault.Report(ctx, id, "成片导出", err)
	phase, message := "failed", "本地导出未完成，已观察原件保留供核对"
	if engineUnconfirmed(err) {
		phase, message = "unknown", "本地观察或进程回收未确认；保留原任务与原件，不会自动重新渲染"
	} else if errors.Is(err, context.Canceled) {
		phase, message = "cancelled", "本地导出已取消，已观察原件保留供核对"
	}
	c.finish(ctx, id, owned, Observation{Phase: phase, Output: output, Problem: message})
}
func (c *Controller) CancelExport(ctx context.Context, owner, project, id string, fresh func(context.Context) error) (Task, error) {
	if fresh == nil {
		return Task{}, fault.New(403, "forbidden", "需要当前账号取消授权")
	}
	if err := fresh(ctx); err != nil {
		return Task{}, err
	}
	c.mu.Lock()
	job := c.jobs[id]
	c.mu.Unlock()
	if job == nil || job.owner != owner || job.project != project {
		current, err := c.Repository.ExportTask(ctx, owner, project, id)
		if err != nil {
			return Task{}, err
		}
		if current.Status == "completed" || current.Status == "failed" || current.Status == "cancelled" {
			return current, nil
		}
		return Task{}, fault.New(409, "render_owner_unavailable", "本进程没有该导出的执行权，保留原任务供核对")
	}
	result, err := c.Repository.RequestExportCancel(ctx, owner, project, id, fresh)
	if err != nil {
		return result, err
	}
	job.cancel()
	return result, nil
}
func (c *Controller) PauseAndDrain(ctx context.Context) error {
	c.mu.Lock()
	c.paused = true
	for _, job := range c.jobs {
		job.cancel()
	}
	c.notify()
	for c.admitting > 0 || len(c.jobs) > 0 {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
		c.mu.Lock()
	}
	c.mu.Unlock()
	return nil
}
func (c *Controller) Resume()     { c.mu.Lock(); c.paused = false; c.notify(); c.mu.Unlock() }
func (c *Controller) Active() int { c.mu.Lock(); defer c.mu.Unlock(); return c.admitting + len(c.jobs) }

// RecoverObserved runs under the application's exclusive startup ownership. It
// delivers known facts only. Unknown entries remain queryable and block the
// original stop checks; there is no queue replay here.
func (c *Controller) RecoverObserved(ctx context.Context) error {
	var problems error
	err := c.Journal.Walk(ctx, func(id string, raw []byte) error {
		resolved, err := c.Repository.ReconcileExportObservation(ctx, raw, c.Publisher.Repository)
		if errors.Is(err, ErrExportRemoved) {
			return ctx.Err()
		}
		if err == nil {
			err = c.Journal.Save(ctx, id, resolved)
		}
		if err == nil {
			_, err = c.Repository.SettleObservedExport(ctx, resolved, c.Publisher.Repository)
			if err == nil {
				var wrapper struct {
					Observation Observation `json:"observation"`
				}
				if json.Unmarshal(resolved, &wrapper) == nil && wrapper.Observation.Phase == "completed" && !wrapper.Observation.Cache {
					if cleaner, ok := c.Journal.(interface {
						ConfirmCompleted(context.Context, string, Output) error
					}); ok {
						err = cleaner.ConfirmCompleted(ctx, id, wrapper.Observation.Output)
					}
				}
			}
		}
		problems = errors.Join(problems, err)
		return ctx.Err()
	})
	return errors.Join(problems, err)
}
