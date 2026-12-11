package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/future-props-lab/video-editor/internal/schema"
)

func importSourceMedia(ctx context.Context, args []string) (SourceAuditReport, error) {
	out := SourceAuditReport{State: "unconfirmed"}
	flags := flag.NewFlagSet("import-source-media", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("request", "", "private request")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return out, ErrSourceBusiness
	}
	raw, e := privatefile.Read(*path, 64<<10)
	var q RuntimeAssemblyRequest
	if e != nil || json.Unmarshal(raw, &q) != nil {
		return out, ErrSourceBusiness
	}
	audit, e := readSourceAuditRequest(q.AuditRequest)
	if e != nil {
		return out, e
	}
	lock, e := lifecycle.Acquire(q.ApplicationRoot)
	if e != nil {
		return out, e
	}
	defer lock.Close()
	raw, e = privatefile.Read(filepath.Join(q.ApplicationRoot, "application-source-publication.json"), 64<<20)
	var p publication.Provider
	if e != nil || json.Unmarshal(raw, &p) != nil || p.Version != 1 || p.State != "verified_stopped" || p.Application != "dsh-video-editor" || p.AccountID != audit.OwnerID || p.Source.ManifestSHA256 != audit.Manifest.SHA256 {
		return out, ErrSourceBusiness
	}
	files, e := schema.Open(ctx, q.ApplicationRoot, "assets")
	if e != nil {
		return out, e
	}
	defer files.Close()
	target, e := schema.Open(ctx, q.ApplicationRoot, "video")
	if e != nil {
		return out, e
	}
	defer target.Close()
	bindings := sourceassets.SourceOriginalBindings{DB: files, Application: "dsh-video-editor", Service: "video"}
	manifest, e := sourcebusiness.ReadManifest(ctx, sourcebusiness.FileEvidence(audit.Manifest))
	if e != nil {
		return out, e
	}
	prefix := ".runtime/independent-services/targets/rendering/accounts/" + audit.OwnerID + "/video-media"
	type artifact struct {
		ambiguous bool
		path      string
		entry     sourcebusiness.ManifestEntry
	}
	lookup := map[string]artifact{}
	for path, v := range manifest.Files {
		if strings.HasPrefix(path, prefix+"/") {
			name := filepath.Base(path)
			if lookup[name].path != "" || lookup[name].ambiguous {
				lookup[name] = artifact{ambiguous: true}
				continue
			}
			lookup[name] = artifact{path: strings.TrimPrefix(path, prefix+"/"), entry: v}
		}
	}
	index := projectassets.SourceMediaIndex{Version: 1, Owner: p.AccountID, Instance: p.Instance, ManifestSHA256: audit.Manifest.SHA256, DatabaseSHA256: audit.Database.SHA256, Files: []projectassets.SourceMediaFile{}}
	source := sourcebusiness.Request{SnapshotRoot: audit.SnapshotRoot, TempDir: audit.TempDir, Manifest: sourcebusiness.FileEvidence(audit.Manifest), Database: sourcebusiness.FileEvidence(audit.Database)}
	e = SourceBusinessReader().WithVerifiedDatabase(ctx, source, func(db *sql.DB, b sourcebusiness.Binding) error {
		if _, e := validateSourceDatabase(ctx, db); e != nil {
			return e
		}
		rows, e := db.QueryContext(ctx, `SELECT m.asset_id,m.project_id,m.fingerprint,m.thumbnail_filename,m.proxy_filename,m.waveform_filename FROM video_editor_asset_metadata m JOIN video_editor_projects p ON p.id=m.project_id WHERE p.owner_user_id=? ORDER BY m.asset_id`, audit.OwnerID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var asset, project string
			var fingerprint, thumbnail, proxy, waveform sql.NullString
			if e = rows.Scan(&asset, &project, &fingerprint, &thumbnail, &proxy, &waveform); e != nil {
				return e
			}
			original, e := bindings.LookupSourceOriginal(ctx, audit.OwnerID, asset)
			if e != nil {
				return e
			}
			var currentFingerprint sql.NullString
			var t, p, w sql.NullString
			if e = target.QueryRowContext(ctx, `SELECT m.fingerprint,m.thumbnail_filename,m.proxy_filename,m.waveform_filename FROM video_editor_asset_metadata m JOIN video_editor_projects p ON p.id=m.project_id WHERE p.owner_user_id=? AND m.project_id=? AND m.asset_id=?`, audit.OwnerID, project, asset).Scan(&currentFingerprint, &t, &p, &w); e != nil {
				return e
			}
			if currentFingerprint != fingerprint || t != thumbnail || p != proxy || w != waveform {
				return sourceFailure("media_target_changed")
			}
			for _, variant := range []struct {
				name, mime string
				file       sql.NullString
			}{{"thumbnail", "image/png", thumbnail}, {"proxy", "video/mp4", proxy}, {"waveform", "image/png", waveform}} {
				if !variant.file.Valid || variant.file.String == "" {
					continue
				}
				a, ok := lookup[variant.file.String]
				if !ok || a.ambiguous || !filepath.IsLocal(a.path) || a.entry.Bytes <= 0 || a.entry.Bytes > 2<<30 {
					return sourceFailure("media_source_missing")
				}
				index.Files = append(index.Files, projectassets.SourceMediaFile{Project: project, Asset: asset, Variant: variant.name, Fingerprint: fingerprint.String, RelativePath: a.path, OriginalSHA256: original.SHA256, Descriptor: projectassets.DerivedFile{Filename: variant.file.String, MIME: variant.mime, SHA256: a.entry.SHA256, ByteSize: a.entry.Bytes}})
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		return b.Validate()
	})
	if e != nil {
		return out, e
	}
	tree, e := sourcebusiness.PreserveTree(ctx, sourcebusiness.TreeContract{Provider: "dsh-video-editor-media-history", SourceRevision: SourceBusinessRevision, RootRelative: prefix, MaximumFiles: 100000, MaximumBytes: 1 << 40, MaximumFileBytes: 2 << 30}, sourcebusiness.TreeRequest{SnapshotRoot: audit.SnapshotRoot, Manifest: sourcebusiness.FileEvidence(audit.Manifest), Destination: filepath.Join(q.ApplicationRoot, "source-video-media")})
	if e != nil || tree.Symlinks != 0 {
		return out, sourceFailure("media_tree")
	}
	index.TreeSHA256 = tree.PlanSHA256
	sort.Slice(index.Files, func(i, j int) bool {
		a, b := index.Files[i], index.Files[j]
		return a.Asset+a.Variant < b.Asset+b.Variant
	})
	dest := filepath.Join(q.ApplicationRoot, "source-video-media.json")
	raw, e = json.Marshal(index)
	if e != nil {
		return out, e
	}
	raw = append(raw, '\n')
	if prior, e := privatefile.Read(dest, 8<<20); e == nil {
		if string(prior) != string(raw) {
			return out, ErrSourceBusiness
		}
	} else if !os.IsNotExist(e) {
		return out, e
	}
	if e = privatefile.Write(dest, raw); e != nil {
		return out, e
	}
	out.OK = true
	out.State = "historical_media_preserved"
	out.MediaFiles = len(index.Files)
	out.MediaTreeSHA256 = tree.PlanSHA256
	return out, nil
}
