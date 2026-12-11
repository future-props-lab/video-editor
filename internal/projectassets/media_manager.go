package projectassets

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"path/filepath"
)

func NewMediaManager(config MediaManagerConfig) (*MediaManager, error) {
	if config.Renderer == nil || config.Originals == nil || config.Delivery == nil || config.Artifacts == nil || config.Journal == nil {
		return nil, mediaUnavailable()
	}
	if _, err := privatefile.CheckRoot(config.TemporaryRoot); err != nil {
		return nil, err
	}
	directory, err := privatefile.OpenDirectory(filepath.Dir(config.TemporaryRoot), filepath.Base(config.TemporaryRoot), false)
	if err != nil {
		return nil, err
	}
	parallel := config.Parallel
	if parallel <= 0 {
		parallel = 1
	}
	if parallel > 4 {
		directory.Close()
		return nil, mediaInvalid("素材并发处理超过边界")
	}
	return &MediaManager{config: config, temporary: directory, slots: make(chan struct{}, parallel), jobs: map[string]*mediaJob{}, delivering: map[string]chan struct{}{}}, nil
}
func (m *MediaManager) Ready() error {
	if m == nil || m.temporary == nil {
		return mediaUnavailable()
	}
	m.mu.Lock()
	paused := m.paused || m.recovering
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return mediaUnavailable()
	}
	if paused {
		return fault.New(409, "video_media_paused", "素材处理已暂停，需显式恢复")
	}
	if err := m.config.Delivery.Ready(); err != nil {
		return err
	}
	return m.config.Renderer.Ready()
}

// Start accepts only the live handles returned by this admission. Background
// work deliberately does not inherit a browser/HTTP/plugin cancellation context.
func (m *MediaManager) Start(handle OwnedMedia, fresh func(context.Context) error) error {
	return m.StartContext(context.Background(), handle, fresh)
}

// StartContext retains the authenticated subject, while ownership of cancellation
// remains with the media job and its existing fresh authorization checks.
func (m *MediaManager) StartContext(parent context.Context, handle OwnedMedia, fresh func(context.Context) error) error {
	if err := m.Ready(); err != nil {
		return err
	}
	if handle == nil || fresh == nil {
		return fault.New(403, "media_owner_required", "需要本次媒体领取及当前账号授权")
	}
	plan, err := handle.Plan()
	if err != nil {
		return err
	}
	if _, err = plan.Bytes(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.paused || m.recovering {
		return fault.New(409, "video_media_paused", "素材处理已暂停")
	}
	if _, exists := m.jobs[plan.ID]; exists {
		return fault.New(409, "media_already_started", "同一媒体领取不能重复提交")
	}
	active := 0
	for _, job := range m.jobs {
		select {
		case <-job.done:
		default:
			active++
		}
	}
	if active >= 128 {
		return fault.New(429, "video_media_queue_full", "本地素材处理队列已满")
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	job := &mediaJob{plan: plan, cancel: cancel, done: make(chan struct{})}
	m.jobs[plan.ID] = job
	go m.run(ctx, job, handle, fresh)
	return nil
}

func startMedia(ctx context.Context, media interface {
	Start(OwnedMedia, func(context.Context) error) error
}, handle OwnedMedia, fresh func(context.Context) error) error {
	if scoped, ok := media.(interface {
		StartContext(context.Context, OwnedMedia, func(context.Context) error) error
	}); ok {
		return scoped.StartContext(ctx, handle, fresh)
	}
	return media.Start(handle, fresh)
}
