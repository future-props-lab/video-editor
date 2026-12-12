package httpapi

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/video-editor/internal/project"
)

type snapshotSubmission struct {
	SnapshotOperations
	owner, data string
	calls       int
}

func (s *snapshotSubmission) Import(ctx context.Context, owner string, upload *os.File, fresh func(context.Context) error) (project.SnapshotImport, error) {
	s.calls++
	s.owner = owner
	data, err := io.ReadAll(upload)
	s.data = string(data)
	if err != nil {
		return project.SnapshotImport{}, err
	}
	return project.SnapshotImport{}, fresh(ctx)
}

func TestSnapshotImportOnlyDispatchesOneCompleteUpload(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		cut   bool
		want  int
	}{
		{"single", []string{"one"}, false, 200},
		{"duplicate", []string{"one", "two"}, false, 422},
		{"empty", []string{""}, false, 422},
		{"truncated", []string{"one"}, true, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := uploadSpoolRoot(t)
			mux := http.NewServeMux()
			ops := &snapshotSubmission{}
			(ProjectSnapshots{Operations: ops, Temporary: root}).Install(mux)
			handler, cookies, csrf := signedVideoHost(t, mux, &ingestTestAuthority{})
			body := new(bytes.Buffer)
			form := multipart.NewWriter(body)
			for _, value := range tc.files {
				part, err := form.CreateFormFile("file", "demo.zip")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(part, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			if tc.cut {
				body.Truncate(body.Len() - len(form.Boundary()) - 10)
			}
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9363/v1/video-editor/projects/snapshot-imports", body)
			req.Header.Set("Origin", "http://127.0.0.1:9363")
			req.Header.Set("Content-Type", form.FormDataContentType())
			req.Header.Set("X-CSRF-Token", csrf)
			for _, cookie := range cookies {
				req.AddCookie(cookie)
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
				t.Fatalf("staging: %v, %v", files, err)
			}
			if res.Code != tc.want {
				t.Fatalf("status %d, dispatched %d times with %q", res.Code, ops.calls, ops.data)
			}
			if tc.want == 200 {
				if ops.calls != 1 || ops.owner != "owner" || ops.data != "one" {
					t.Fatal(ops)
				}
			} else if ops.calls != 0 || !strings.Contains(res.Body.String(), "invalid_project_snapshot") {
				t.Fatalf("unexpected dispatch or error: %d, %s", ops.calls, res.Body)
			}
		})
	}
}
