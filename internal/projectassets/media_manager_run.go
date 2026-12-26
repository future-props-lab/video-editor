package projectassets

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"os"
	"path/filepath"
	"time"
)

func (m *MediaManager) run(ctx context.Context, job *mediaJob, handle OwnedMedia, fresh func(context.Context) error) {
	fault.Step(ctx, job.plan.ID, "素材任务已排队", "queued", "")
	var problem error
	defer func() { fault.Report(ctx, job.plan.ID, "素材交付", problem) }()
	defer func() { job.cancel(); m.mu.Lock(); job.problem = problem; close(job.done); m.mu.Unlock() }()
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		problem = m.rejectUnissued(job, handle, "cancelled")
		return
	}
	plan, err := handle.Issue(ctx, fresh)
	if err != nil {
		if MediaUnconfirmed(err) {
			problem = err
			return
		}
		fault.Report(ctx, job.plan.ID, "领取素材任务", err)
		status := "failed"
		if errors.Is(err, context.Canceled) {
			status = "cancelled"
		}
		problem = m.rejectUnissued(job, handle, status)
		return
	}
	result := MediaResult{Variants: map[string]DerivedFile{}}
	outputs := map[string]*os.File{}
	retain := true
	defer func() {
		for _, file := range outputs {
			if !retain {
				_ = m.temporary.RemoveFile(context.Background(), filepath.Base(file.Name()), func(current *os.File) error {
					if current == nil {
						return nil
					}
					a, err := current.Stat()
					if err != nil {
						return err
					}
					b, err := file.Stat()
					if err != nil {
						return err
					}
					if !os.SameFile(a, b) {
						return mediaInvalid("素材临时文件身份已变化")
					}
					return nil
				})
			}
			file.Close()
		}
	}()
	for _, variant := range []string{"proxy", "thumbnail", "waveform"} {
		file, err := os.CreateTemp(m.config.TemporaryRoot, "media-output-*")
		if err != nil {
			fault.Report(ctx, job.plan.ID, "素材处理", err)
			problem = m.complete(job, handle, result, outputs, err, fresh)
			return
		}
		outputs[variant] = file
		// Match the path-created descriptor to the anchored namespace before any
		// engine receives it. A replaced ancestor cannot redirect publication.
		anchored, err := m.temporary.Open(filepath.Base(file.Name()), 0)
		if err != nil {
			fault.Report(ctx, job.plan.ID, "素材处理", err)
			problem = m.complete(job, handle, result, outputs, err, fresh)
			return
		}
		a, ea := anchored.Stat()
		b, eb := file.Stat()
		anchored.Close()
		if ea != nil || eb != nil || !os.SameFile(a, b) {
			problem = m.complete(job, handle, result, outputs, mediaInvalid("素材临时目录身份已变化"), fresh)
			return
		}
	}
	if err = m.persistCustody(job, handle, outputs, nil, ""); err != nil {
		problem = PreserveMediaUncertainty(err)
		return
	}
	fact := OriginalFact{Original: Original{ID: plan.Descriptor.AssetID, Kind: plan.Descriptor.Kind}, Description: contracts.OriginalDescription{Filename: plan.Descriptor.Filename, MIMEType: plan.Descriptor.MIME, ByteSize: plan.Descriptor.ByteSize, ContentSHA256: plan.Descriptor.SHA256}}
	source, err := ReadVerifiedOriginal(ctx, m.config.Originals, plan.Owner, plan.Project, fact)
	if err == nil {
		if err = handle.Check(ctx, fresh); err == nil {
			fault.Step(ctx, job.plan.ID, "素材原件已校验，开始处理", "processing", "")
			result, err = m.config.Renderer.Process(ctx, plan.Descriptor, source, outputs)
		}
		source.Close()
	}
	fault.Report(ctx, job.plan.ID, "素材处理", err)
	problem = m.complete(job, handle, result, outputs, err, fresh)
	if problem == nil && err == nil {
		fault.Step(ctx, job.plan.ID, "素材结果已保存", "saved", "")
	}
	retain = problem != nil
}
func (m *MediaManager) complete(job *mediaJob, handle OwnedMedia, result MediaResult, outputs map[string]*os.File, execution error, fresh func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	status := "completed"
	description := ""
	if execution != nil {
		status = "failed"
		description = "本地素材处理失败，原件已保留"
		if errors.Is(execution, context.Canceled) {
			status = "cancelled"
			description = "剪辑素材处理已取消"
		}
	}
	if MediaUnconfirmed(execution) || result.ExecutionUnconfirmed {
		status = "unknown"
		description = "素材执行或回收尚未确认，保留原件与结果供核对"
	}
	for variant, file := range outputs {
		info, err := file.Stat()
		descriptor, exists := result.Variants[variant]
		if err != nil || info.Size() > 0 && (!exists || descriptor.ByteSize != info.Size()) {
			status = "unknown"
			description = "唯一媒体输出与观察描述尚未确认，保留供核对"
			execution = PreserveMediaUncertainty(execution)
		}
	}
	if err := m.persistCustody(job, handle, outputs, &result, status); err != nil {
		return PreserveMediaUncertainty(err)
	}
	var artifact *MediaArtifact
	if len(result.Variants) > 0 || status == "completed" {
		var err error
		artifact, err = m.config.Artifacts.Preserve(ctx, job.plan, result, outputs)
		if err != nil {
			return PreserveMediaUncertainty(err)
		}
	}
	observation := MediaObservation{Status: status, Result: result, Artifact: artifact, Problem: description}
	raw, err := handle.Receipt(observation)
	if err != nil {
		return PreserveMediaUncertainty(err)
	}
	if _, err = m.config.Journal.Put(ctx, "media-"+job.plan.ID, raw, ""); err != nil {
		return PreserveMediaUncertainty(err)
	}
	if err = m.config.Delivery.RecordMedia(ctx, raw); err != nil {
		return PreserveMediaUncertainty(err)
	}
	if status == "unknown" {
		return PreserveMediaUncertainty(execution)
	}
	if err = m.config.Delivery.DeliverMedia(ctx, raw, fresh); err != nil {
		return err
	}
	_ = m.config.Journal.RemoveKnown(ctx, "custody-"+job.plan.ID, job.custodySHA)
	return nil
}
func (m *MediaManager) rejectUnissued(job *mediaJob, handle OwnedMedia, status string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := handle.Receipt(MediaObservation{Status: status, Result: MediaResult{Variants: map[string]DerivedFile{}}, Problem: "素材处理未开始，原件已保留"})
	if err != nil {
		return err
	}
	if _, err = m.config.Journal.Put(ctx, "media-"+job.plan.ID, raw, ""); err != nil {
		return PreserveMediaUncertainty(err)
	}
	return handle.RejectUnissued(ctx, raw)
}
