// Package timeline coordinates editing through owner-bound storage/media ports.
package timeline

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
)

type Repository interface {
	Timeline(context.Context, string, string) (project.Timeline, error)
	ReplayTimeline(context.Context, string, string, document.Batch) (bool, error)
	CommitTimeline(context.Context, string, string, document.Batch, document.Document, func(context.Context) error) (project.Timeline, error)
}
type Media interface {
	TimelineFacts(context.Context, string, string, []string) (map[string]document.AssetFact, error)
}
type Merges interface {
	MergeContexts(context.Context, string, string, document.Batch) (map[string]map[string]any, error)
}
type Service struct {
	Merges     Merges
	Repository Repository
	Media      Media
}

func (s Service) Execute(ctx context.Context, owner, id string, batch document.Batch, fresh func(context.Context) error) (project.Timeline, error) {
	current, err := s.Repository.Timeline(ctx, owner, id)
	if err != nil {
		return project.Timeline{}, err
	}
	if replayed, err := s.Repository.ReplayTimeline(ctx, owner, id, batch); err != nil {
		return project.Timeline{}, err
	} else if replayed {
		return s.Repository.Timeline(ctx, owner, id)
	}
	if current.Revision != batch.Expected {
		return project.Timeline{}, fault.Revision(batch.Expected, current.Revision, current)
	}
	source, err := document.Normalize(current.Document)
	if err != nil {
		return project.Timeline{}, err
	}
	contexts := map[string]map[string]any{}
	if s.Merges != nil {
		contexts, err = s.Merges.MergeContexts(ctx, owner, id, batch)
		if err != nil {
			return project.Timeline{}, err
		}
	}
	candidate, err := source.ApplyWithMerges(batch, contexts)
	if err != nil {
		return project.Timeline{}, err
	}
	facts := map[string]document.AssetFact{}
	if ids := candidate.ReferenceIDs(); len(ids) > 0 {
		facts, err = s.Media.TimelineFacts(ctx, owner, id, ids)
		if err != nil {
			return project.Timeline{}, err
		}
	}
	if err := candidate.ValidateAssets(facts); err != nil {
		return project.Timeline{}, err
	}
	for _, id := range batch.AlignmentAssets(candidate) {
		fact, ok := facts[id]
		if !ok || fact.Kind != "audio" || fact.Processing != "ready" {
			return project.Timeline{}, fault.New(422, "audio_not_ready", "音频素材尚未准备好")
		}
	}
	return s.Repository.CommitTimeline(ctx, owner, id, batch, candidate, fresh)
}
