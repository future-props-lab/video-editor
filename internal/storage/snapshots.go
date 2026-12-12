package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/projectarchive"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
)

type SnapshotAsset struct {
	ID       string `json:"id"`
	Filename string `json:"original_filename"`
	Name     string `json:"display_name"`
	Kind     string `json:"media_kind"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
}
type SnapshotProject struct {
	Title             string  `json:"title"`
	Status            string  `json:"status"`
	SourceApplication *string `json:"source_application"`
	SourceProject     *string `json:"source_project_id"`
	SourceRevision    *int64  `json:"source_revision"`
	Compiler          *string `json:"source_compiler_version"`
}
type SnapshotPayload struct {
	Version  int             `json:"schema_version"`
	Project  SnapshotProject `json:"project"`
	Timeline json.RawMessage `json:"timeline"`
	Assets   []SnapshotAsset `json:"assets"`
}
type Snapshots struct {
	Projects  *Projects
	Originals *assets.Store
	Temporary string
}

func snapshotInvalid(message string) error {
	return fault.New(422, "invalid_project_snapshot", message)
}

func (s Snapshots) Export(ctx context.Context, owner, id string, fresh func(context.Context) error) (*os.File, string, error) {
	p, err := s.Projects.Get(ctx, owner, id)
	if err != nil {
		return nil, "", err
	}
	timeline, err := s.Projects.TimelineSnapshot(ctx, owner, id)
	if err != nil {
		return nil, "", err
	}
	doc, err := document.Normalize(timeline.Document)
	if err != nil {
		return nil, "", err
	}
	originals, err := s.Originals.ProjectFiles(ctx, owner, id, assets.VideoProject)
	if err != nil {
		return nil, "", err
	}
	sort.Slice(originals, func(i, j int) bool { return originals[i].ID < originals[j].ID })
	required := map[string]bool{}
	for _, identity := range doc.ReferenceIDs() {
		required[identity] = true
	}
	excluded := map[string]bool{}
	rows, err := s.Projects.db.QueryContext(ctx, `SELECT output_asset_id,result_detail FROM video_editor_tasks WHERE owner_user_id=? AND project_id=? AND kind IN ('render','segment_export','asset_bake')`, owner, id)
	if err != nil {
		return nil, "", err
	}
	for rows.Next() {
		var output *string
		var detail string
		if err = rows.Scan(&output, &detail); err != nil {
			rows.Close()
			return nil, "", err
		}
		if output != nil {
			excluded[*output] = true
		}
		var parsed struct {
			Segments []struct {
				Asset  string `json:"assetId"`
				Status string
			}
		}
		if json.Unmarshal([]byte(detail), &parsed) != nil {
			rows.Close()
			return nil, "", snapshotInvalid("任务快照无效")
		}
		for _, segment := range parsed.Segments {
			if segment.Status == "completed" {
				excluded[segment.Asset] = true
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, "", err
	}
	payload := SnapshotPayload{Version: 1, Project: SnapshotProject{p.Title, p.Status, p.SourceApplication, p.SourceProject, p.SourceRevision, p.Compiler}, Timeline: timeline.Document, Assets: []SnapshotAsset{}}
	sources := make([]projectarchive.Source, 0, len(originals))
	for _, a := range originals {
		if excluded[a.ID] && !required[a.ID] {
			continue
		}
		if a.OwnerID != owner || !a.VideoProjectID.Valid || a.VideoProjectID.String != id || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
			return nil, "", snapshotInvalid("素材范围不符")
		}
		delete(required, a.ID)
		sources = append(sources, projectarchive.Source{
			ID: a.ID, Bytes: a.ByteSize,
			Open: func(ctx context.Context) (*os.File, error) {
				input, record, err := s.Originals.Content(ctx, owner, a.ID)
				if err != nil {
					return nil, err
				}
				if record.Revision != a.Revision || record.ByteSize != a.ByteSize {
					input.Close()
					return nil, fault.New(409, "snapshot_source_changed", "项目素材已变化")
				}
				return input, nil
			},
		})
		payload.Assets = append(payload.Assets, SnapshotAsset{a.ID, a.OriginalFilename, a.DisplayName, a.Kind, a.MIMEType, a.ByteSize})
	}
	if len(required) > 0 {
		return nil, "", fault.New(409, "snapshot_source_missing", "项目素材文件不存在，无法生成完整快照")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	source, err := json.Marshal(p)
	if err != nil {
		return nil, "", err
	}
	file, err := projectarchive.StageExport(ctx, s.Temporary, "video-editor", source, raw, sources, func() error {
		if err := assetFresh(ctx, fresh); err != nil {
			return err
		}
		current, err := s.Projects.TimelineSnapshot(ctx, owner, id)
		if err != nil {
			return err
		}
		latest, err := s.Projects.Get(ctx, owner, id)
		if err != nil {
			return err
		}
		if current.Revision != timeline.Revision || !bytes.Equal(current.Document, timeline.Document) || latest.Revision != p.Revision {
			return fault.New(409, "snapshot_source_changed", "导出期间项目已变化")
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return file, projectarchive.DownloadName(p.Title, "video-editor"), nil
}

type ParsedSnapshot struct {
	Archive *projectarchive.Archive
	SHA     string
	Payload SnapshotPayload
}

// ParseSnapshot owns only the video document and metadata checks. The
// shared reader validates the envelope before an import can be reserved.
func ParseSnapshot(ctx context.Context, input *os.File) (ParsedSnapshot, error) {
	var result ParsedSnapshot
	archive, sha, err := projectarchive.OpenFile(ctx, input, "video-editor")
	if err != nil {
		return result, err
	}
	if json.Unmarshal(archive.Project, &result.Payload) != nil {
		return result, snapshotInvalid("项目结构无效")
	}
	p := result.Payload
	title, err := project.CleanTitle(p.Project.Title)
	if err != nil {
		return result, err
	}
	result.Payload.Project.Title = title
	if p.Version != 1 || p.Assets == nil || len(p.Assets) != len(archive.Manifest.Assets) || (p.Project.Status != "draft" && p.Project.Status != "completed") {
		return result, snapshotInvalid("视频剪辑项目状态或素材列表无效")
	}
	for _, v := range []struct {
		p *string
		n int
	}{{p.Project.SourceApplication, 32}, {p.Project.SourceProject, 36}, {p.Project.Compiler, 64}} {
		if v.p != nil && utf8.RuneCountInString(*v.p) > v.n {
			return result, snapshotInvalid("视频剪辑项目来源信息无效")
		}
	}
	if p.Project.SourceRevision != nil && *p.Project.SourceRevision < 0 {
		return result, snapshotInvalid("项目来源修订无效")
	}
	doc, err := document.Normalize(p.Timeline)
	if err != nil {
		return result, err
	}
	result.Payload.Timeline, err = doc.JSON()
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for i, a := range result.Payload.Assets {
		d, ok := archive.Asset(a.ID)
		filename := path.Base(a.Filename)
		if !ok || len(d.Path) > 255 || seen[a.ID] || a.Bytes != d.Bytes || filename == "." || filename == "/" || filename == "" || strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 255 || !projectarchive.ValidMediaKind(a.Kind) || a.MIME == "" {
			return result, snapshotInvalid("视频剪辑快照素材元数据无效")
		}
		seen[a.ID] = true
		result.Payload.Assets[i].Filename = filename
		result.Payload.Assets[i].Name = strings.TrimSpace(a.Name)
	}
	for _, id := range doc.ReferenceIDs() {
		if !seen[id] {
			return result, snapshotInvalid("时间线引用的素材未包含在项目快照中")
		}
	}
	result.Archive, result.SHA = archive, sha
	return result, nil
}
