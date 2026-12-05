package storage

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

func seedSourceAsset(t *testing.T, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, owner, id, filename, updated string, visual, galgame, video any) {
	t.Helper()
	_, err := q.ExecContext(context.Background(), `INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,project_id,galgame_project_id,video_editor_project_id,created_at,updated_at) VALUES(?,?,?,?,?,2,'video','video/mp4',24,0,?,?,?,?,?)`, id, owner, filename, "Name "+id, "key-"+id, visual, galgame, video, "2026-01-01T00:00:00Z", updated)
	if err != nil {
		t.Fatal(err)
	}
}
func TestProjectAssetSourcesReadActualOwnerLedgerAndOriginalLabels(t *testing.T) {
	_, files, _ := videoExportFixtureWithAssets(t)
	ctx := context.Background()
	sources, err := NewProjectAssetSources(ctx, files)
	if err != nil {
		t.Fatal(err)
	}
	seedSourceAsset(t, files, "owner", "library", "movie.mp4", "2026-01-01T00:00:01Z", nil, nil, nil)
	seedSourceAsset(t, files, "owner", "visual", "movie.MOV", "2026-01-01T00:00:02Z", "visual-project", nil, nil)
	seedSourceAsset(t, files, "owner", "galgame", "movie.mkv", "2026-01-01T00:00:03Z", nil, "story", nil)
	seedSourceAsset(t, files, "owner", "already-video", "movie.mp4", "2026-01-01T00:00:04Z", nil, nil, "video-project")
	seedSourceAsset(t, files, "owner", "video-empty-still-bound", "movie.mp4", "2026-01-01T00:00:05Z", nil, nil, "")
	seedSourceAsset(t, files, "owner", "unsupported", "file.svg", "2026-01-01T00:00:06Z", nil, nil, nil)
	seedSourceAsset(t, files, "other", "foreign", "movie.mp4", "2026-01-01T00:00:07Z", nil, nil, nil)
	result, err := sources.ProjectAssetSources(ctx, "owner")
	if err != nil || len(result) != 3 {
		t.Fatal(result, err)
	}
	for index, want := range []struct{ id, application string }{{"galgame", "galgame-workshop"}, {"visual", "visual-workshop"}, {"library", "file-library"}} {
		if result[index].ID != want.id || result[index].Application != want.application {
			t.Fatal(index, result[index])
		}
	}
	foreign, err := sources.ProjectAssetSources(ctx, "other")
	if err != nil || len(foreign) != 1 || foreign[0].ID != "foreign" {
		t.Fatal(foreign, err)
	}
	if _, err = sources.ProjectAssetSources(ctx, ""); err == nil {
		t.Fatal("missing owner accepted")
	}
}
func TestProjectAssetSourcesFilterAfterOriginalLimitWithoutCreatingState(t *testing.T) {
	s, files, _ := videoExportFixtureWithAssets(t)
	ctx := context.Background()
	sources, err := NewProjectAssetSources(ctx, files)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := files.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for index := range 500 {
		seedSourceAsset(t, tx, "owner", fmt.Sprintf("skip-%03d", index), "file.txt", fmt.Sprintf("2026-01-%03d", index), nil, nil, nil)
	}
	seedSourceAsset(t, tx, "owner", "eligible-after-limit", "movie.mp4", "0000-01-01", nil, nil, nil)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	result, err := sources.ProjectAssetSources(ctx, "owner")
	if err != nil || len(result) != 0 {
		t.Fatal("filtered before source LIMIT", len(result), err)
	}
	if _, err = files.Exec(`UPDATE visual_assets SET original_filename='now.MP4' WHERE id='skip-499'`); err != nil {
		t.Fatal(err)
	}
	result, err = sources.ProjectAssetSources(ctx, "owner")
	if err != nil || len(result) != 1 || result[0].ID != "skip-499" {
		t.Fatal(result, err)
	}
	var intakes, tasks int
	if err = s.db.QueryRow(`SELECT count(*) FROM video_asset_intakes`).Scan(&intakes); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM video_editor_tasks`).Scan(&tasks); err != nil || intakes != 0 || tasks != 0 {
		t.Fatal("read created work", intakes, tasks, err)
	}
}
