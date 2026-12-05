package storage

import (
	"context"
	"strings"
	"testing"
)

func TestProjectTaskHistoryPreservesOriginalRowsAndAccountKindBoundary(t *testing.T) {
	s := videoExportFixture(t)
	p, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	for _, row := range []struct{ id, owner, kind, state string }{
		{"merge", "owner", "clip_merge", "running"},
		{"segment", "owner", "segment_export", "cancelled"},
		{"foreign", "other", "clip_merge", "completed"},
		{"bake", "owner", "asset_bake", "failed"},
	} {
		_, err := s.db.Exec(`INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,cancel_requested,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,17,'{}','{}',?,0,3,'2026-12-01 00:00:00','2026-12-02 00:00:00')`, row.id, row.owner, p.ID, row.id, row.kind, row.state, `{"id":9007199254740993,"whole":1.0}`)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"clip_merge", "segment_export", "asset_bake"} {
		items, err := s.ProjectTaskHistory(ctx, "owner", p.ID, kind)
		if err != nil || len(items) != 1 || items[0].Kind != kind || items[0].Progress != 17 || items[0].Revision != 3 || !strings.Contains(string(items[0].Detail), "9007199254740993") || !strings.Contains(string(items[0].Detail), "1.0") {
			t.Fatal(items, err)
		}
		if _, err = s.ProjectHistoricalTask(ctx, "owner", p.ID, kind, items[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ProjectTaskHistory(ctx, "other", p.ID, "clip_merge"); err == nil {
		t.Fatal("foreign project history exposed")
	}
	if _, err := s.ProjectHistoricalTask(ctx, "owner", p.ID, "segment_export", "merge"); err == nil {
		t.Fatal("wrong kind task exposed")
	}
	if _, err := s.ProjectTaskHistory(ctx, "owner", p.ID, "future"); err == nil {
		t.Fatal("unknown task kind accepted")
	}
	var claims int
	if err := s.db.QueryRow(`SELECT count(*) FROM video_go_export_attempts_v1`).Scan(&claims); err != nil || claims != 0 {
		t.Fatal("history query created execution claims", claims, err)
	}
}
