package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/google/uuid"
	"time"
)

type Projects struct {
	db         *sql.DB
	References *retention.Source
	Files      ProjectMedia
}

type ProjectMedia interface {
	ProjectFiles(context.Context, string, string, assets.ProjectScope) ([]assets.Asset, error)
}

func NewProjects(db *sql.DB, refs *retention.Source, files ProjectMedia) *Projects {
	return &Projects{db: db, References: refs, Files: files}
}

type query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type scanner interface{ Scan(...any) error }

const columns = "id,title,status,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT),source_application,source_project_id,source_revision,source_compiler_version"

func stamp() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02T15:04:05.000000Z")
}
func timestamp(value string) string {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05.999999999-07:00"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format("2006-01-02T15:04:05.000000Z")
		}
	}
	return value
}
func scan(row scanner) (project.Project, error) {
	var out project.Project
	err := row.Scan(&out.ID, &out.Title, &out.Status, &out.Revision, &out.Created, &out.Updated, &out.SourceApplication, &out.SourceProject, &out.SourceRevision, &out.Compiler)
	if err == sql.ErrNoRows {
		return out, fault.New(404, "not_found", "剪辑项目不存在")
	}
	out.Created = timestamp(out.Created)
	out.Updated = timestamp(out.Updated)
	return out, err
}
func load(ctx context.Context, q query, owner, id string) (project.Project, error) {
	return scan(q.QueryRowContext(ctx, "SELECT "+columns+" FROM video_editor_projects WHERE owner_user_id=? AND id=?", owner, id))
}
func (s *Projects) Get(ctx context.Context, owner, id string) (project.Project, error) {
	return availableProject(ctx, s.db, owner, id)
}
func (s *Projects) List(ctx context.Context, owner string) ([]project.Project, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM video_editor_projects WHERE owner_user_id=? AND id NOT IN (SELECT project_id FROM video_go_project_removals_v1) ORDER BY updated_at DESC,created_at DESC,id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []project.Project{}
	for rows.Next() {
		row, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
func (s *Projects) Timeline(ctx context.Context, owner, id string) (project.Timeline, error) {
	out, err := s.TimelineSnapshot(ctx, owner, id)
	if err != nil {
		return out, err
	}
	doc, err := document.Normalize(out.Document)
	if err != nil {
		return out, err
	}
	out.Document, err = doc.JSON()
	return out, err
}

// TimelineSnapshot retains the stored wire input for exact source fingerprints
// and one-pass normalization at the frame/use-case boundary.
func (s *Projects) TimelineSnapshot(ctx context.Context, owner, id string) (project.Timeline, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return project.Timeline{}, err
	}
	return timelineSnapshot(ctx, s.db, owner, id)
}
func timelineSnapshot(ctx context.Context, q query, owner, id string) (project.Timeline, error) {
	var out project.Timeline
	var raw string
	err := q.QueryRowContext(ctx, `SELECT t.project_id,t.document,t.revision,CAST(t.updated_at AS TEXT) FROM video_editor_timelines t JOIN video_editor_projects p ON p.id=t.project_id WHERE p.owner_user_id=? AND p.id=?`, owner, id).Scan(&out.ProjectID, &raw, &out.Revision, &out.Updated)
	if err == sql.ErrNoRows {
		return out, fault.New(404, "not_found", "时间轴不存在")
	}
	if err != nil {
		return out, err
	}
	if !json.Valid([]byte(raw)) {
		return out, fault.New(409, "timeline_invalid", "原时间轴内容无效，请保留原件后核对")
	}
	out.Document = json.RawMessage(raw)
	out.Updated = timestamp(out.Updated)
	return out, nil
}
func replay(ctx context.Context, q operations.Query, scope operations.Scope) (project.Project, bool, error) {
	raw, found, err := operations.Lookup(ctx, q, scope)
	var out project.Project
	if err != nil || !found {
		return out, found, err
	}
	// Versions before creation receipt cleanup left a result behind on removal.
	removed, err := projectRemoved(ctx, q, scope.Owner, scope.Resource)
	if err != nil {
		return project.Project{}, true, err
	}
	if removed {
		return project.Project{}, true, fault.New(410, "project_deleted", "此创建操作对应的项目已删除")
	}
	if json.Unmarshal(raw, &out) != nil || out.ID != scope.Resource {
		return project.Project{}, true, errors.New("项目创建回执身份无效")
	}
	return out, true, nil
}
func (s *Projects) abort(prepared retention.Prepared) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.References.AbortAfterRollback(ctx, prepared) == nil {
		_ = s.References.Deliver(ctx, prepared.Owner, prepared.RequestID)
	}
}
func (s *Projects) Create(ctx context.Context, owner, request string, input project.CreateInput, fresh func(context.Context) error) (project.Project, error) {
	if fresh == nil {
		return project.Project{}, fault.New(503, "project_authorization_unavailable", "项目创建授权不可用")
	}
	raw, err := jsonio.PythonJSONCompact(input)
	if err != nil {
		return project.Project{}, err
	}
	sum := sha256.Sum256(raw)
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("video-project\x00"+owner+"\x00"+request)).String()
	scope := operations.Scope{Owner: owner, Kind: "video-project-create", Resource: id, Request: request, Fingerprint: hex.EncodeToString(sum[:])}
	receipt := operations.AuthorizedReplay(ctx, scope, fresh, replay)
	if saved, found, err := receipt(s.db); found || err != nil {
		return saved, err
	}
	if err := operations.Reserve(ctx, s.db, scope); err != nil {
		return project.Project{}, err
	}
	prepared, err := s.References.Prepare(ctx, owner, assets.ReferenceChange{RequestID: uuid.NewString(), Kind: "project", ResourceID: id, Expected: -1, Assets: []string{}})
	if err != nil {
		if saved, found, replayErr := receipt(s.db); found || replayErr != nil {
			return saved, replayErr
		}
		return project.Project{}, err
	}
	timelinePins, err := s.References.Prepare(ctx, owner, assets.ReferenceChange{RequestID: uuid.NewString(), Kind: "timeline", ResourceID: id, Expected: -1, Assets: []string{}})
	if err != nil {
		s.abort(prepared)
		if saved, found, replayErr := receipt(s.db); found || replayErr != nil {
			return saved, replayErr
		}
		return project.Project{}, err
	}
	abortCreation := func() { s.abort(prepared); s.abort(timelinePins) }
	if err := fresh(ctx); err != nil {
		abortCreation()
		return project.Project{}, err
	}
	var result project.Project
	created := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if saved, found, err := receipt(tx); found || err != nil {
			result = saved
			return err
		}
		now := stamp()
		if err := operations.RequireProjectInsert(tx.ExecContext(ctx, `INSERT INTO video_editor_projects(id,owner_user_id,title,status,revision,created_at,updated_at) VALUES(?,?,?,'draft',0,?,?)`, id, owner, input.Title, now, now)); err != nil {
			return err
		}
		if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO video_editor_timelines(project_id,document,revision,updated_at) VALUES(?,?,0,?)", id, string(project.DefaultTimeline()), now)); err != nil {
			return err
		}
		if err := s.References.Record(ctx, tx, prepared, 0, false); err != nil {
			return err
		}
		if err := s.References.Record(ctx, tx, timelinePins, 0, false); err != nil {
			return err
		}
		result = project.Project{ID: id, Title: input.Title, Status: "draft", Created: now, Updated: now}
		if err := operations.Record(ctx, tx, scope, result); err != nil {
			return err
		}
		if err := fresh(ctx); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		s.References.AbortOnError(err, prepared, timelinePins)
		return project.Project{}, err
	}
	if !created {
		abortCreation()
		return result, nil
	}
	if err := s.References.Deliver(ctx, owner, prepared.RequestID); err != nil {
		return result, fault.New(503, "retention_unconfirmed", "项目已保存，素材引用仍待核对，请读取原请求")
	}
	if err := s.References.Deliver(ctx, owner, timelinePins.RequestID); err != nil {
		return result, fault.New(503, "retention_unconfirmed", "项目已保存，时间线素材引用仍待核对，请读取原请求")
	}
	return result, nil
}

func (s *Projects) Patch(ctx context.Context, owner, id string, input project.PatchInput, fresh func(context.Context) error) (project.Project, error) {
	var out project.Project
	if fresh == nil {
		return out, fault.New(503, "project_authorization_unavailable", "项目修改授权不可用")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := fresh(ctx); err != nil {
			return err
		}
		current, err := availableProject(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		expected := int64(*input.Expected)
		if current.Revision != expected {
			return fault.Revision(expected, current.Revision, current)
		}
		if input.Title != nil {
			current.Title = *input.Title
		}
		if input.Status != nil {
			current.Status = *input.Status
		}
		current.Revision++
		current.Updated = stamp()
		if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE video_editor_projects SET title=?,status=?,revision=?,updated_at=? WHERE owner_user_id=? AND id=? AND revision=?", current.Title, current.Status, current.Revision, current.Updated, owner, id, expected)); err != nil {
			return err
		}
		if err := fresh(ctx); err != nil {
			return err
		}
		out = current
		return nil
	})
	return out, err
}
