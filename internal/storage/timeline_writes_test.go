package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	timelinecase "github.com/future-props-lab/video-editor/internal/usecase/timeline"
)

func timelineCommand(t *testing.T, raw string) document.Batch {
	t.Helper()
	batch, err := document.DecodeBatch(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return batch
}

const addColorCommand = `{"expectedRevision":0,"requestId":"color-once","operations":[{"type":"addClip","clip":{"id":"color","kind":"color","trackId":"visual-1","name":"Black","timelineStartUs":0,"durationUs":1000000,"color":"#000000"}}]}`

func timelineProject(t *testing.T, s *Projects) project.Project {
	t.Helper()
	p, err := (project.Service{Repository: s}).Create(context.Background(), "owner", "timeline-project", project.CreateInput{Title: "Timeline"}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTimelinePersistsOperationReceiptAndReplayReturnsCurrentSnapshot(t *testing.T) {
	s := fixture(t)
	p := timelineProject(t, s)
	service := timelinecase.Service{Repository: s, Media: s}
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	first := timelineCommand(t, addColorCommand)
	result, err := service.Execute(ctx, "owner", p.ID, first, fresh)
	if err != nil || result.Revision != 1 {
		t.Fatal("first edit", err)
	}
	second := timelineCommand(t, `{"expectedRevision":1,"requestId":"color-update","operations":[{"type":"updateClip","clipId":"color","patch":{"color":"#abcdef"}}]}`)
	if result, err := service.Execute(ctx, "owner", p.ID, second, fresh); err != nil || result.Revision != 2 {
		t.Fatal("next edit", err)
	}
	replayed, err := service.Execute(ctx, "owner", p.ID, first, fresh)
	if err != nil || replayed.Revision != 2 || !strings.Contains(string(replayed.Document), "#abcdef") {
		t.Fatal("replay rewound or repeated old edit", err)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM video_editor_operation_batches WHERE project_id=?`, p.ID).Scan(&rows); err != nil || rows != 2 {
		t.Fatal("receipt duplication", err, rows)
	}
	changed := timelineCommand(t, strings.Replace(addColorCommand, "#000000", "#ffffff", 1))
	if _, err := service.Execute(ctx, "owner", p.ID, changed, fresh); err == nil {
		t.Fatal("request id reused for changed operations")
	} else {
		var f *fault.Error
		if !errors.As(err, &f) || f.Code != "request_id_reused" {
			t.Fatal(err)
		}
	}
	if _, err := service.Execute(ctx, "foreign", p.ID, first, fresh); err == nil {
		t.Fatal("cross account operation replay")
	}
	stale := timelineCommand(t, strings.Replace(addColorCommand, "color-once", "other-request", 1))
	if _, err := service.Execute(ctx, "owner", p.ID, stale, fresh); err == nil {
		t.Fatal("stale command accepted")
	} else {
		var conflict *fault.Error
		if !errors.As(err, &conflict) || conflict.Status != 409 || !strings.Contains(string(conflict.Current), "#abcdef") {
			t.Fatal("conflict missing current draft", err)
		}
	}
}

func TestTimelineRevocationAfterPreparationRollsBackRowsAndPins(t *testing.T) {
	s := fixture(t)
	p := timelineProject(t, s)
	service := timelinecase.Service{Repository: s, Media: s}
	ctx := context.Background()
	_, err := service.Execute(ctx, "owner", p.ID, timelineCommand(t, addColorCommand), func(context.Context) error { return errors.New("synthetic revocation") })
	if err == nil {
		t.Fatal("revoked actor wrote timeline")
	}
	current, err := s.Timeline(ctx, "owner", p.ID)
	if err != nil || current.Revision != 0 || strings.Contains(string(current.Document), `"id":"color"`) {
		t.Fatal("revoked edit changed document", err)
	}
	var rows, pending int
	if err := s.db.QueryRow(`SELECT count(*) FROM video_editor_operation_batches`).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("rollback leaked receipt", err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM video_reference_mutations WHERE state!='delivered'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("rollback lost pin outcome", err, pending)
	}
}

func TestConcurrentIdenticalTimelineCommandsExecuteOnce(t *testing.T) {
	s := fixture(t)
	p := timelineProject(t, s)
	service := timelinecase.Service{Repository: s, Media: s}
	batch := timelineCommand(t, addColorCommand)
	results := make(chan error, 8)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-start
			out, err := service.Execute(context.Background(), "owner", p.ID, batch, func(context.Context) error { return nil })
			if err == nil && out.Revision != 1 {
				err = errors.New("unexpected revision")
			}
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal("idempotent concurrent request", err)
		}
	}
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM video_editor_operation_batches`).Scan(&rows); err != nil || rows != 1 {
		t.Fatal("duplicate operation", err, rows)
	}
}

func TestHistoricalOperationReceiptNumbersStayExact(t *testing.T) {
	for _, c := range []struct {
		A, B  string
		Equal bool
	}{
		{`{"value":1}`, `{"value":1.0}`, true},
		{`{"value":true}`, `{"value":1}`, true},
		{`{"value":9007199254740993}`, `{"value":9007199254740993.0}`, true},
		{`{"value":9007199254740993}`, `{"value":9007199254740992}`, false},
		{`{"value":1e999999999}`, `{"value":1e999999999}`, true},
	} {
		a, err := receiptValue([]byte(c.A))
		if err != nil {
			t.Fatal(err)
		}
		b, err := receiptValue([]byte(c.B))
		if err != nil {
			t.Fatal(err)
		}
		if sameReceiptValue(a, b) != c.Equal {
			t.Fatal("historical JSON comparison changed", c.A, c.B)
		}
	}
}
