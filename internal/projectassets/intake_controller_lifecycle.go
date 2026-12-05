package projectassets

import (
	"context"
	"strings"

	"github.com/future-props-lab/fpl-kit/fault"
)

func (c *IntakeController) PauseAndDrain(ctx context.Context) error {
	c.mu.Lock()
	c.paused = true
	operations := make([]*intakeOperation, 0, len(c.operations))
	for op := range c.operations {
		op.cancel()
		operations = append(operations, op)
	}
	c.mu.Unlock()
	mediaErr := c.config.Media.PauseAndDrain(ctx)
	for _, op := range operations {
		select {
		case <-op.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, op := range operations {
		if op.unconfirmed {
			return fault.New(409, "video_asset_intake_unconfirmed", "原件摄取有未确认回执，保留服务供核对")
		}
	}
	return mediaErr
}
func (c *IntakeController) Resume() {
	c.mu.Lock()
	c.paused = false
	c.mu.Unlock()
	c.config.Media.Resume()
}

// Recover never stages/copies or starts a media process. Registration evidence
// can deliver already published originals and cancel provably unissued work.
func (c *IntakeController) Recover(ctx context.Context) error {
	c.mu.Lock()
	for op := range c.operations {
		select {
		case <-op.done:
		default:
			c.mu.Unlock()
			return fault.New(409, "video_asset_intake_active", "素材摄取仍在执行")
		}
	}
	c.mu.Unlock()
	records, err := c.config.Journal.Records(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		if strings.HasPrefix(record.Key, "registration-") {
			if err = c.config.Repository.RestoreIntakeRegistration(ctx, record.Raw); err != nil {
				return err
			}
		}
	}
	return c.config.Media.Recover(ctx)
}
