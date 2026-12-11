package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/project"
	"os"
	"strings"
	"testing"
)

type mediaPort struct{ files []assets.Asset }

func (p mediaPort) ProjectFiles(context.Context, string, string, assets.ProjectScope) ([]assets.Asset, error) {
	return p.files, nil
}
func TestEditorReadsUseOwnedMetadataAndDoNotInventMediaOrPreviews(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	p, err := (project.Service{Repository: s}).Create(ctx, "owner", "read-project", project.CreateInput{Title: "Reads"}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, read := range []func(context.Context, string, string) ([]json.RawMessage, error){s.Media, s.Previews} {
		items, err := read(ctx, "owner", p.ID)
		if err != nil || len(items) != 0 {
			t.Fatal("new project natural empty state", err)
		}
		if _, err := read(ctx, "foreign", p.ID); err == nil {
			t.Fatal("foreign project read")
		}
	}
	s.Files = mediaPort{[]assets.Asset{{ID: "file", OwnerID: "owner", VideoProjectID: sql.NullString{String: p.ID, Valid: true}, OriginalFilename: "image.png", DisplayName: "Image", Kind: "image", MIMEType: "image/png", ByteSize: 42, CreatedAt: "2026-01-02 03:04:05.000000"}}}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO video_editor_asset_metadata(asset_id,project_id,processing_status,probe,fingerprint,default_effects,revision,created_at,updated_at) VALUES('file',?,'ready','{"width":100}','fingerprint','{}',2,?,?)`, p.ID, stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	media, err := s.Media(ctx, "owner", p.ID)
	if err != nil || len(media) != 1 || !strings.Contains(string(media[0]), `"revision":2`) || strings.Contains(string(media[0]), "storage_key") || !strings.Contains(string(media[0]), "2026-01-02T03:04:05.000000Z") {
		t.Fatal("metadata/original projection", err)
	}
	s.Files = mediaPort{[]assets.Asset{{ID: "file", OwnerID: "other", VideoProjectID: sql.NullString{String: p.ID, Valid: true}}}}
	if _, err := s.Media(ctx, "owner", p.ID); err == nil {
		t.Fatal("replacement media port crossed account boundary")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO video_editor_tasks(id,owner_user_id,project_id,request_id,kind,status,progress,request_payload,snapshot_document,result_detail,revision,created_at,updated_at,cancel_requested) VALUES('cached','owner',?,'preview-once','preview_render','completed',100,'{"expectedRevision":0}','{}','{"fingerprint":"old-fingerprint"}',1,?,?,0)`, p.ID, stamp(), stamp()); err != nil {
		t.Fatal(err)
	}
	previews, err := s.Previews(ctx, "owner", p.ID)
	if err != nil || len(previews) != 1 || !strings.Contains(string(previews[0]), `"valid":false`) || !strings.Contains(string(previews[0]), `"mediaUrl":null`) {
		t.Fatal("obsolete cache fabricated as ready", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE video_editor_tasks SET result_detail='{"retired":true}' WHERE id='cached'`); err != nil {
		t.Fatal(err)
	}
	if previews, err := s.Previews(ctx, "owner", p.ID); err != nil || len(previews) != 0 {
		t.Fatal("retired cache returned", err)
	}
	fixture, err := os.ReadFile("testdata/python-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		Project     string          `json:"project"`
		Document    json.RawMessage `json:"document"`
		Fingerprint string          `json:"fingerprint"`
		Ready       bool            `json:"ready"`
	}
	if json.Unmarshal(fixture, &source) != nil || source.Project != p.ID {
		t.Fatal("source preflight fixture identity differs")
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE video_editor_timelines SET document=? WHERE project_id=?", string(source.Document), p.ID); err != nil {
		t.Fatal(err)
	}
	fingerprint, ready, err := s.previewIdentity(ctx, "owner", p.ID)
	if err != nil || fingerprint != source.Fingerprint || ready != source.Ready {
		t.Fatal("source preview fingerprint differs", err)
	}
	detail, _ := json.Marshal(map[string]any{"fingerprint": fingerprint})
	if _, err := s.db.ExecContext(ctx, "UPDATE video_editor_tasks SET result_detail=? WHERE id='cached'", string(detail)); err != nil {
		t.Fatal(err)
	}
	if previews, err := s.Previews(ctx, "owner", p.ID); err != nil || len(previews) != 1 || !strings.Contains(string(previews[0]), `"valid":true`) {
		t.Fatal("current source cache not recognized", err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE video_editor_timelines SET revision=1 WHERE project_id=?", p.ID); err != nil {
		t.Fatal(err)
	}
	if previews, err := s.Previews(ctx, "owner", p.ID); err != nil || len(previews) != 1 || !strings.Contains(string(previews[0]), `"valid":false`) {
		t.Fatal("changed timeline kept old cache valid", err)
	}
}
