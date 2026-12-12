package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type syntheticIngest struct {
	uploads, copies     int
	owner, project, sha string
	authority           *ingestTestAuthority
	revokeAfter         bool
}

func (*syntheticIngest) Ready() error { return nil }
func (s *syntheticIngest) Upload(_ context.Context, owner, project string, d contracts.OriginalDescription, file *os.File, _ func(context.Context) error) ([]projectassets.Original, error) {
	s.uploads++
	s.owner = owner
	s.project = project
	hash := sha256.New()
	_, err := io.Copy(hash, file)
	if err != nil {
		return nil, err
	}
	s.sha = hex.EncodeToString(hash.Sum(nil))
	if s.revokeAfter {
		s.authority.revoked = true
	}
	return []projectassets.Original{{ID: "accepted"}}, nil
}
func (s *syntheticIngest) Copy(_ context.Context, owner, project string, _ projectassets.CopyQuery, _ func(context.Context) error) ([]projectassets.Original, error) {
	s.copies++
	s.owner = owner
	s.project = project
	return []projectassets.Original{{ID: "accepted"}}, nil
}
func (*syntheticIngest) Media(context.Context, string, string) ([]json.RawMessage, error) {
	return []json.RawMessage{json.RawMessage(`{"id":"other-existing"}`), json.RawMessage(`{"id":"accepted","processingStatus":"queued"}`)}, nil
}
func syntheticIngestHost(t *testing.T) (http.Handler, *syntheticIngest, []*http.Cookie, string) {
	t.Helper()
	authority := &ingestTestAuthority{}
	ingest := &syntheticIngest{authority: authority}
	mux := http.NewServeMux()
	(ProjectAssets{Submitter: ingest, Records: ingest, UploadTemporaryRoot: uploadSpoolRoot(t)}).Install(mux)
	handler, cookies, csrf := signedVideoHost(t, mux, authority)
	return handler, ingest, cookies, csrf
}

func TestSyntheticAuthorityProjectAssetHTTPChecksCSRFAndLateRevocation(t *testing.T) {
	handler, ingest, cookies, csrf := syntheticIngestHost(t)
	invoke := func(body io.Reader, kind, token string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/video-editor/projects/project/assets", body)
		request.Header.Set("Content-Type", kind)
		request.Header.Set("Origin", "http://127.0.0.1:9363")
		request.Header.Set("X-CSRF-Token", token)
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	body, kind := multipartUpload(t, []byte("synthetic transport only"), "image.png", "image/png")
	response := invoke(body, kind, "wrong")
	if response.Code != 403 || ingest.uploads != 0 {
		t.Fatal("CSRF allowed admission", response.Code, ingest.uploads)
	}
	body, kind = multipartUpload(t, []byte("synthetic transport only"), "image.png", "image/png")
	response = invoke(body, kind, csrf)
	if response.Code != 200 || ingest.uploads != 1 || ingest.owner != "owner" || ingest.project != "project" || !strings.Contains(response.Body.String(), "accepted") || strings.Contains(response.Body.String(), "other-existing") {
		t.Fatal(response.Code, response.Body.String(), ingest)
	}
	ingest.revokeAfter = true
	body, kind = multipartUpload(t, []byte("synthetic transport only"), "image.png", "image/png")
	response = invoke(body, kind, csrf)
	if response.Code != 401 || strings.Contains(response.Body.String(), "accepted") {
		t.Fatal("revoked request received result", response.Code, response.Body.String())
	}
}
