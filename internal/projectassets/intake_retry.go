package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

func (c *IntakeController) Retry(request context.Context, owner, project, asset string, fresh func(context.Context) error) ([]Original, error) {
	if err := c.Ready(); err != nil {
		return nil, err
	}
	if c.config.Retries == nil {
		return nil, mediaUnavailable()
	}
	if fresh == nil {
		return nil, fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	if err := fresh(request); err != nil {
		return nil, err
	}
	if err := request.Err(); err != nil {
		return nil, err
	}
	source, record, err := c.config.Originals.Content(request, owner, asset)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, mediaUnavailable()
	}
	defer source.Close()
	if record.OwnerID != owner || record.ID != asset || !record.VideoProjectID.Valid || record.VideoProjectID.String != project || record.ProjectID.Valid || record.GalgameProjectID.Valid || record.MotionProjectID.Valid {
		return nil, fault.New(404, "not_found", "素材不存在")
	}
	pending, err := c.config.Retries.MediaPending(request, owner, project, asset)
	if err != nil {
		return nil, err
	}
	if pending != nil {
		if pending.Native && (pending.Phase == "observed" || pending.Phase == "unknown") {
			if err = c.config.Media.ResumeDelivery(request, owner, project, pending.TaskID, fresh); err != nil {
				var public *fault.Error
				if !errors.As(err, &public) || (public.Code != "video_media_active" && public.Code != "video_media_delivery_active") {
					return nil, err
				}
			}
		}
		return []Original{OriginalFrom(record)}, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(request), 3*time.Minute)
	op := &intakeOperation{cancel: cancel, done: make(chan struct{})}
	c.mu.Lock()
	if c.paused || c.recovering {
		c.mu.Unlock()
		cancel()
		return nil, fault.New(409, "video_asset_intakes_paused", "素材处理已暂停")
	}
	c.operations[op] = true
	c.mu.Unlock()
	var problem error
	defer func() {
		cancel()
		c.mu.Lock()
		op.unconfirmed = isIntakeUnconfirmed(problem)
		if !op.unconfirmed {
			delete(c.operations, op)
		}
		close(op.done)
		c.mu.Unlock()
	}()
	fail := func(err error) ([]Original, error) { problem = err; return nil, err }
	before, err := mediaVersion(source)
	if err != nil {
		return fail(err)
	}
	if before.info.Size() != record.ByteSize {
		return fail(mediaInvalid("原件长度与账本不符"))
	}
	hash := sha256.New()
	count, err := io.Copy(hash, mediaContextReader{ctx, io.NewSectionReader(source, 0, record.ByteSize)})
	if err != nil {
		return fail(err)
	}
	if count != record.ByteSize {
		return fail(mediaInvalid("原件读取不完整"))
	}
	if err = before.matches(source); err != nil {
		return fail(err)
	}
	fact := OriginalFact{Original: OriginalFrom(record), Description: contracts.OriginalDescription{Filename: record.OriginalFilename, MIMEType: record.MIMEType, ByteSize: record.ByteSize, ContentSHA256: hex.EncodeToString(hash.Sum(nil))}}
	prepared, err := c.config.Retries.PrepareMediaRetry(ctx, owner, project, fact, fresh)
	if err != nil {
		return fail(err)
	}
	plan := prepared.Plan()
	if _, err = c.config.Journal.Put(ctx, "retry-"+plan.ID, prepared.Receipt(), ""); err != nil {
		return fail(PreserveMediaUncertainty(err))
	}
	handle, pending, err := prepared.Commit(ctx, fresh)
	if err != nil {
		return fail(err)
	}
	if pending != nil {
		return []Original{OriginalFrom(record)}, nil
	}
	if handle == nil {
		return fail(PreserveMediaUncertainty(mediaInvalid("素材重试准入未返回本次领取")))
	}
	if err = startMedia(ctx, c.config.Media, handle, fresh); err != nil {
		raw, receiptErr := handle.Receipt(MediaObservation{Status: "cancelled", Result: MediaResult{Variants: map[string]DerivedFile{}}, Problem: "素材重试未开始，原件已保留"})
		if receiptErr != nil {
			return fail(PreserveMediaUncertainty(receiptErr))
		}
		if _, receiptErr = c.config.Journal.Put(ctx, "media-"+plan.ID, raw, ""); receiptErr != nil {
			return fail(PreserveMediaUncertainty(receiptErr))
		}
		if receiptErr = handle.RejectUnissued(ctx, raw); receiptErr != nil {
			return fail(PreserveMediaUncertainty(receiptErr))
		}
	}
	return []Original{OriginalFrom(record)}, nil
}
