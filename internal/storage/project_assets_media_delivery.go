package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"time"
)

// ProjectMediaDelivery binds exactly this application's source store and its
// verified private artifact port. No browser path or service token is accepted.
type ProjectMediaDelivery struct {
	Store *ProjectAssetIntakes
	Files MediaArtifactVerifier
}

func (d ProjectMediaDelivery) RecordMedia(ctx context.Context, raw []byte) error {
	h, evidence, err := d.Store.readMediaEvidence(raw)
	if err != nil {
		return err
	}
	var phase string
	if err = d.Store.db.QueryRowContext(ctx, `SELECT phase FROM video_go_media_attempts_v1 WHERE task_id=?`, h.plan.ID).Scan(&phase); err != nil {
		return err
	}
	if phase == "reserved" && (evidence.Observation.Status == "failed" || evidence.Observation.Status == "cancelled") {
		return h.RejectUnissued(ctx, raw)
	}
	return d.Store.ObserveMedia(ctx, raw)
}
func (d ProjectMediaDelivery) DeliverMedia(ctx context.Context, raw []byte, fresh func(context.Context) error) error {
	return d.Store.SettleMedia(ctx, raw, d.Files, fresh)
}

func (d ProjectMediaDelivery) Ready() error {
	if d.Store == nil || d.Store.db == nil || d.Files == nil {
		return fault.New(503, "video_media_unavailable", "媒体处理账本或文件端口不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return d.Store.db.PingContext(ctx)
}
