package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
	"golang.org/x/text/cases"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

const snapshotLimit int64 = 8 << 30
const snapshotJSONLimit int64 = 10 << 20

type SnapshotFile struct {
	SourceID string `json:"source_id"`
	Path     string `json:"path"`
	Bytes    int64  `json:"byte_size"`
	SHA      string `json:"sha256"`
}
type SnapshotManifest struct {
	Format       string          `json:"format"`
	Version      int             `json:"format_version"`
	Application  string          `json:"application_id"`
	Exported     string          `json:"exported_at"`
	Source       json.RawMessage `json:"source_project"`
	ProjectBytes int64           `json:"project_byte_size"`
	ProjectSHA   string          `json:"project_sha256"`
	Assets       []SnapshotFile  `json:"assets"`
}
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

// Retry wiring is installed by the HTTP use case; archive settlement itself
// never acquires a media execution handle on restart.
func snapshotInvalid(message string) error {
	return fault.New(422, "invalid_project_snapshot", message)
}
func snapshotName(title string) string {
	title = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, title)
	title = strings.Trim(title, " .")
	if title == "" {
		title = "project"
	}
	runes := []rune(title)
	if len(runes) > 80 {
		title = string(runes[:80])
	}
	return title + "-video-editor-snapshot.zip"
}
func hashBytes(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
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
	selected := []assets.Asset{}
	var total int64
	for _, a := range originals {
		if excluded[a.ID] && !required[a.ID] {
			continue
		}
		if a.OwnerID != owner || !a.VideoProjectID.Valid || a.VideoProjectID.String != id || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
			return nil, "", snapshotInvalid("素材范围不符")
		}
		if a.ByteSize < 1 || a.ByteSize > snapshotLimit-total {
			return nil, "", fault.New(413, "snapshot_too_large", "项目快照超过大小限制")
		}
		total += a.ByteSize
		delete(required, a.ID)
		selected = append(selected, a)
		payload.Assets = append(payload.Assets, SnapshotAsset{a.ID, a.OriginalFilename, a.DisplayName, a.Kind, a.MIMEType, a.ByteSize})
	}
	if len(required) > 0 {
		return nil, "", fault.New(409, "snapshot_source_missing", "项目素材文件不存在，无法生成完整快照")
	}
	if len(selected) > 9998 {
		return nil, "", fault.New(413, "snapshot_too_many_files", "项目快照文件数量超过限制")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	if len(raw) > int(snapshotJSONLimit) {
		return nil, "", fault.New(413, "snapshot_too_large", "项目结构超过限制")
	}
	root, err := privatefile.CheckRoot(s.Temporary)
	if err != nil {
		return nil, "", err
	}
	file, err := os.CreateTemp(root, "snapshot-export-")
	if err != nil {
		return nil, "", err
	}
	file.Chmod(0600)
	complete := false
	defer func() {
		if !complete {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	archive := zip.NewWriter(file)
	write := func(name string, data []byte) error {
		entry, e := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if e != nil {
			return e
		}
		_, e = entry.Write(data)
		return e
	}
	if err = write("project.json", raw); err != nil {
		return nil, "", err
	}
	source, _ := json.Marshal(p)
	manifest := SnapshotManifest{Format: "future-props-project-snapshot", Version: 1, Application: "video-editor", Exported: stamp(), Source: source, ProjectBytes: int64(len(raw)), ProjectSHA: hashBytes(raw), Assets: []SnapshotFile{}}
	for i, a := range selected {
		if err = ctx.Err(); err != nil {
			return nil, "", err
		}
		input, record, e := s.Originals.Content(ctx, owner, a.ID)
		if e != nil {
			return nil, "", e
		}
		if record.Revision != a.Revision || record.ByteSize != a.ByteSize {
			input.Close()
			return nil, "", fault.New(409, "snapshot_source_changed", "项目素材已变化")
		}
		name := fmt.Sprintf("assets/%06d", i+1)
		entry, e := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if e != nil {
			input.Close()
			return nil, "", e
		}
		hash := sha256.New()
		n, e := io.Copy(io.MultiWriter(entry, hash), snapshotReader{ctx, io.NewSectionReader(input, 0, a.ByteSize+1)})
		input.Close()
		if e != nil {
			return nil, "", e
		}
		if n != a.ByteSize {
			return nil, "", fault.New(409, "snapshot_source_changed", "项目素材长度已变化")
		}
		manifest.Assets = append(manifest.Assets, SnapshotFile{a.ID, name, n, hex.EncodeToString(hash.Sum(nil))})
	}
	manifestRaw, _ := json.Marshal(manifest)
	if err = write("manifest.json", manifestRaw); err != nil {
		return nil, "", err
	}
	if err = archive.Close(); err != nil {
		return nil, "", err
	}
	if err = file.Sync(); err != nil {
		return nil, "", err
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return nil, "", err
	}
	current, err := s.Projects.TimelineSnapshot(ctx, owner, id)
	if err != nil {
		return nil, "", err
	}
	latest, err := s.Projects.Get(ctx, owner, id)
	if err != nil {
		return nil, "", err
	}
	if current.Revision != timeline.Revision || !bytes.Equal(current.Document, timeline.Document) || latest.Revision != p.Revision {
		return nil, "", fault.New(409, "snapshot_source_changed", "导出期间项目已变化")
	}
	file.Seek(0, 0)
	complete = true
	return file, snapshotName(p.Title), nil
}

type snapshotReader struct {
	context.Context
	io.Reader
}

func (r snapshotReader) Read(b []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

type ParsedSnapshot struct {
	Manifest SnapshotManifest
	Payload  SnapshotPayload
	Files    map[string]*zip.File
}

func ParseSnapshot(ctx context.Context, input *os.File) (ParsedSnapshot, error) {
	var result ParsedSnapshot
	info, err := input.Stat()
	if err != nil {
		return result, err
	}
	files, err := zipguard.Open(input, info.Size(), zipguard.Limits{Entries: 10000, ArchiveBytes: snapshotLimit, ExpandedBytes: snapshotLimit})
	if err != nil {
		return result, err
	}
	folded := map[string]*zip.File{}
	for name, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		key := cases.Fold().String(path.Clean(name))
		if folded[key] != nil {
			return result, snapshotInvalid("项目快照包含重复路径")
		}
		folded[key] = f
	}
	read := func(name string) ([]byte, error) {
		f := folded[name]
		if f == nil {
			return nil, snapshotInvalid("缺少项目快照清单或结构")
		}
		b := new(bytes.Buffer)
		if err := zipguard.Copy(ctx, f, b, snapshotJSONLimit); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	manifestRaw, err := read("manifest.json")
	if err != nil {
		return result, err
	}
	if json.Unmarshal(manifestRaw, &result.Manifest) != nil {
		return result, snapshotInvalid("项目清单无效")
	}
	m := result.Manifest
	if m.Format != "future-props-project-snapshot" || m.Version != 1 || m.Application != "video-editor" || m.Assets == nil || len(m.Assets) > 9998 || m.ProjectBytes < 2 || m.ProjectBytes > snapshotJSONLimit || !validSHA(m.ProjectSHA) || len(m.Exported) < 1 || utf8.RuneCountInString(m.Exported) > 64 {
		return result, snapshotInvalid("项目清单版本或应用无效")
	}
	raw, err := read("project.json")
	if err != nil {
		return result, err
	}
	if int64(len(raw)) != m.ProjectBytes || hashBytes(raw) != m.ProjectSHA {
		return result, snapshotInvalid("项目结构完整性校验失败")
	}
	if json.Unmarshal(raw, &result.Payload) != nil {
		return result, snapshotInvalid("项目结构无效")
	}
	p := result.Payload
	title, err := project.CleanTitle(p.Project.Title)
	if err != nil {
		return result, err
	}
	result.Payload.Project.Title = title
	if p.Version != 1 || p.Assets == nil || len(p.Assets) != len(m.Assets) || (p.Project.Status != "draft" && p.Project.Status != "completed") {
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
	result.Files = map[string]*zip.File{}
	names := map[string]bool{"manifest.json": true, "project.json": true}
	descriptors := map[string]SnapshotFile{}
	for _, a := range m.Assets {
		key := cases.Fold().String(path.Clean(a.Path))
		if a.SourceID == "" || utf8.RuneCountInString(a.SourceID) > 64 || names[key] || descriptors[a.SourceID].SourceID != "" || len(a.Path) > 255 || a.Bytes < 1 || !validSHA(a.SHA) || folded[key] == nil || int64(folded[key].UncompressedSize64) != a.Bytes {
			return result, snapshotInvalid("项目素材清单无效")
		}
		names[key] = true
		descriptors[a.SourceID] = a
		result.Files[a.SourceID] = folded[key]
	}
	if len(names) != len(folded) {
		return result, snapshotInvalid("项目快照包含未声明文件")
	}
	seen := map[string]bool{}
	for i, a := range result.Payload.Assets {
		d, ok := descriptors[a.ID]
		filename := path.Base(a.Filename)
		if !ok || seen[a.ID] || a.Bytes != d.Bytes || filename == "." || filename == "/" || filename == "" || strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 255 || !strings.Contains("|image|video|audio|font|document|", "|"+a.Kind+"|") || a.MIME == "" {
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
	return result, nil
}
func validSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
