package projectassets

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strings"
)

func (m *MediaManager) Wait(ctx context.Context, owner, project, id string) error {
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil || job.plan.Owner != owner || job.plan.Project != project {
		return fault.New(404, "not_found", "本次素材任务不存在")
	}
	select {
	case <-job.done:
		m.mu.Lock()
		err := job.problem
		m.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (m *MediaManager) Cancel(owner, project, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil || job.plan.Owner != owner || job.plan.Project != project {
		return fault.New(404, "not_found", "本次素材任务不存在")
	}
	job.cancel()
	return nil
}
func (m *MediaManager) PauseAndDrain(ctx context.Context) error {
	m.mu.Lock()
	m.paused = true
	m.stopping = true
	deliveries := []chan struct{}{}
	for _, done := range m.delivering {
		deliveries = append(deliveries, done)
	}
	jobs := make([]*mediaJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		job.cancel()
		jobs = append(jobs, job)
	}
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.stopping = false; m.mu.Unlock() }()
	for _, done := range deliveries {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, job := range jobs {
		select {
		case <-job.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range jobs {
		if job.problem != nil {
			return fault.New(409, "video_media_unconfirmed", "素材任务仍有未确认结果，保留服务供核对")
		}
	}
	return nil
}
func (m *MediaManager) Resume() { m.mu.Lock(); m.paused = false; m.mu.Unlock() }
func (m *MediaManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if len(m.delivering) > 0 {
		return fault.New(409, "video_media_active", "素材结果仍在交付，不能关闭文件端口")
	}
	for _, job := range m.jobs {
		select {
		case <-job.done:
		default:
			return fault.New(409, "video_media_active", "素材任务仍在执行，不能关闭文件端口")
		}
	}
	m.closed = true
	return m.temporary.Close()
}

// Recover only delivers durable observations. It never reconstructs an Issue
// handle or invokes the renderer, including queued/unknown imported records.
func (m *MediaManager) Recover(ctx context.Context) error {
	m.mu.Lock()
	if m.recovering || len(m.delivering) > 0 || m.closed {
		m.mu.Unlock()
		return fault.New(409, "video_media_recovery_active", "素材核对已在进行")
	}
	for _, job := range m.jobs {
		select {
		case <-job.done:
		default:
			m.mu.Unlock()
			return fault.New(409, "video_media_active", "素材任务仍在执行，不能启动恢复")
		}
	}
	m.recovering = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.recovering = false; m.mu.Unlock() }()

	records, err := m.config.Journal.Records(ctx)
	if err != nil {
		return err
	}
	normal := map[string]bool{}
	for _, record := range records {
		if strings.HasPrefix(record.Key, "media-") {
			normal[record.Key] = true
		}
	}
	for _, record := range records {
		if strings.HasPrefix(record.Key, "custody-") {
			id := strings.TrimPrefix(record.Key, "custody-")
			if normal["media-"+id] {
				continue
			}
			_, custody, readErr := m.readCustody(ctx, id)
			if readErr != nil {
				return readErr
			}
			record = JournalRecord{Key: "media-" + id, Raw: custody.Proof}
		}
		if !strings.HasPrefix(record.Key, "media-") {
			continue
		}
		var header struct {
			Plan MediaPlan `json:"plan"`
		}
		if json.Unmarshal(record.Raw, &header) != nil || record.Key != "media-"+header.Plan.ID {
			return mediaInvalid("媒体journal身份不符")
		}
		if _, err = header.Plan.Bytes(); err != nil {
			return err
		}
		if err = m.config.Delivery.RecordMedia(ctx, record.Raw); err == nil {
			err = m.config.Delivery.DeliverMedia(ctx, record.Raw, nil)
		}
		// A missing authorization or unknown result is retained as an inactive held
		// job. It blocks stop/replay until explicit result review/authorization.
		m.mu.Lock()
		if existing := m.jobs[header.Plan.ID]; existing != nil {
			existing.problem = err
		} else {
			done := make(chan struct{})
			close(done)
			m.jobs[header.Plan.ID] = &mediaJob{plan: header.Plan, cancel: func() {}, done: done, problem: err}
		}
		m.mu.Unlock()
	}
	return nil
}
func (m *MediaManager) ResumeDelivery(ctx context.Context, owner, project, id string, fresh func(context.Context) error) error {
	if fresh == nil {
		return fault.New(403, "media_owner_required", "需要当前账号授权交付媒体结果")
	}
	m.mu.Lock()
	if m.closed || m.recovering || m.stopping || m.delivering[id] != nil {
		m.mu.Unlock()
		return fault.New(409, "video_media_delivery_active", "媒体交付或停服核对已在进行")
	}
	done := make(chan struct{})
	m.delivering[id] = done
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.delivering, id); close(done); m.mu.Unlock() }()
	m.mu.Lock()
	if job := m.jobs[id]; job != nil {
		select {
		case <-job.done:
		default:
			m.mu.Unlock()
			return fault.New(409, "video_media_active", "素材任务仍在执行")
		}
	}
	m.mu.Unlock()

	if err := fresh(ctx); err != nil {
		return err
	}
	record, err := m.config.Journal.Read(ctx, "media-"+id)
	if err != nil {
		if isMissingMediaJournal(err) {
			err = m.resumeCustody(ctx, owner, project, id, fresh)
			if err == nil {
				m.mu.Lock()
				if job := m.jobs[id]; job != nil {
					job.problem = nil
				}
				m.mu.Unlock()
			}
			return err
		}
		return err
	}
	var header struct {
		Plan MediaPlan `json:"plan"`
	}
	if json.Unmarshal(record.Raw, &header) != nil || header.Plan.ID != id || header.Plan.Owner != owner || header.Plan.Project != project {
		return fault.New(404, "not_found", "素材结果不存在")
	}
	if err = m.config.Delivery.RecordMedia(ctx, record.Raw); err != nil {
		return err
	}
	if err = m.config.Delivery.DeliverMedia(ctx, record.Raw, fresh); err != nil {
		return err
	}
	m.mu.Lock()
	if job := m.jobs[id]; job != nil {
		select {
		case <-job.done:
			job.problem = nil
		default:
		}
	}
	m.mu.Unlock()
	return nil
}
