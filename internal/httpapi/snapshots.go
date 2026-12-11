package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/project"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"io"
	"mime"
	"net/http"
	"os"
	"time"
)

type SnapshotOperations interface {
	Export(context.Context, string, string, func(context.Context) error) (*os.File, string, error)
	Import(context.Context, string, *os.File, func(context.Context) error) (project.SnapshotImport, error)
}
type SnapshotMedia interface {
	Retry(context.Context, string, string, string, func(context.Context) error) ([]projectassets.Original, error)
}
type ProjectSnapshots struct {
	Operations SnapshotOperations
	Media      SnapshotMedia
	Temporary  string
}

func (a ProjectSnapshots) Install(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/video-editor/projects/{project}/snapshot", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		file, name, err := a.Operations.Export(r.Context(), actor.OwnerID, r.PathValue("project"), actor.Refresh)
		if err != nil {
			return err
		}
		defer func() { file.Close(); os.Remove(file.Name()) }()
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, time.Time{}, file)
		return nil
	}))
	mux.HandleFunc("POST /v1/video-editor/projects/snapshot-imports", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if _, err = privatefile.CheckRoot(a.Temporary); err != nil {
			return err
		}
		r.Body = http.MaxBytesReader(w, r.Body, (8<<30)+(1<<20))
		reader, err := r.MultipartReader()
		if err != nil {
			return fault.New(422, "validation_error", "需要工程包文件")
		}
		var upload *os.File
		defer func() {
			if upload != nil {
				upload.Close()
				os.Remove(upload.Name())
			}
		}()
		for {
			part, e := reader.NextPart()
			if e == io.EOF {
				break
			}
			if e != nil {
				return fault.New(422, "invalid_project_snapshot", "工程包上传不完整")
			}
			if part.FormName() != "file" || part.FileName() == "" {
				_, e = io.Copy(io.Discard, io.LimitReader(part, 8193))
				part.Close()
				if e != nil {
					return e
				}
				continue
			}
			if upload != nil {
				upload.Close()
				os.Remove(upload.Name())
			}
			upload, e = os.CreateTemp(a.Temporary, "snapshot-upload-")
			if e != nil {
				part.Close()
				return e
			}
			upload.Chmod(0600)
			n, e := io.Copy(upload, io.LimitReader(part, (8<<30)+1))
			part.Close()
			if e != nil {
				return e
			}
			if n > 8<<30 {
				return fault.New(413, "snapshot_too_large", "工程包超过大小限制")
			}
		}
		if upload == nil {
			return fault.New(422, "validation_error", "需要工程包文件")
		}
		if err = upload.Sync(); err != nil {
			return err
		}
		upload.Seek(0, 0)
		result, err := a.Operations.Import(r.Context(), actor.OwnerID, upload, actor.Refresh)
		if err != nil {
			return err
		}
		// This explicit import request may start preparation of its own newly
		// published originals. Startup recovery only delivers archive facts.
		if a.Media != nil {
			for _, id := range result.Assets {
				if _, err = a.Media.Retry(context.WithoutCancel(r.Context()), actor.OwnerID, result.Project.ID, id, actor.Refresh); err != nil {
					return err
				}
			}
		}
		if err = actor.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"project": result.Project, "warnings": []any{}})
		return nil
	}))
}
