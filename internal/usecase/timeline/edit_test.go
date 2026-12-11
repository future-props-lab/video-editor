package timeline

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
)

type fakeEdits struct {
	current project.Timeline
	commits int
}

func (s *fakeEdits) Timeline(context.Context, string, string) (project.Timeline, error) {
	return s.current, nil
}
func (s *fakeEdits) ReplayTimeline(context.Context, string, string, document.Batch) (bool, error) {
	return false, nil
}
func (s *fakeEdits) CommitTimeline(ctx context.Context, owner, id string, batch document.Batch, doc document.Document, fresh func(context.Context) error) (project.Timeline, error) {
	s.commits++
	raw, err := doc.JSON()
	return project.Timeline{ProjectID: id, Document: raw, Revision: 1}, err
}

type fakeMedia struct{ fact document.AssetFact }

func (m fakeMedia) TimelineFacts(ctx context.Context, owner, id string, ids []string) (map[string]document.AssetFact, error) {
	if owner != "owner" || id != "project" || len(ids) != 1 || ids[0] != "audio" {
		return nil, errors.New("scope not forwarded")
	}
	return map[string]document.AssetFact{"audio": m.fact}, nil
}

func TestAlignmentRequiresReadyAudioEvenWhenVideoCanSupplyOrdinaryAudio(t *testing.T) {
	raw := json.RawMessage(`{"tracks":[{"id":"audio","kind":"audio","name":"Audio","order":0,"clips":[{"id":"a","kind":"audio","trackId":"audio","name":"A","assetId":"audio","timelineStartUs":0,"durationUs":1000000},{"id":"b","kind":"audio","trackId":"audio","name":"B","assetId":"audio","timelineStartUs":1000000,"durationUs":1000000}]}]}`)
	batch, err := document.DecodeBatch(json.RawMessage(`{"expectedRevision":0,"requestId":"align-once","operations":[{"type":"alignAudioSeam","fromClipId":"a","toClipId":"b","sourceInUs":300000,"fadeDurationUs":100000,"transitionId":"seam"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind, state string
		allowed     bool
	}{{"audio", "ready", true}, {"audio", "processing", false}, {"video", "ready", false}} {
		t.Run(c.kind+"/"+c.state, func(t *testing.T) {
			repository := &fakeEdits{current: project.Timeline{ProjectID: "project", Document: raw}}
			service := Service{Repository: repository, Media: fakeMedia{document.AssetFact{Kind: c.kind, Processing: c.state, DurationUS: 10_000_000}}}
			_, err := service.Execute(context.Background(), "owner", "project", batch, func(context.Context) error { return nil })
			if c.allowed {
				if err != nil || repository.commits != 1 {
					t.Fatal("ready audio rejected", err)
				}
			} else {
				var f *fault.Error
				if !errors.As(err, &f) || f.Code != "audio_not_ready" || repository.commits != 0 {
					t.Fatal("unready/wrong kind reached commit", err)
				}
			}
		})
	}
}
