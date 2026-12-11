package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/video-editor/internal/httpapi"
)

// Identity is deliberately synthetic; business HTTP, original SQLite/Assets,
// native media process and derivative reads are real. The five-service Core
// authorization/browser flow remains the parent integration fixture's job.
type mediaHTTPAuthority struct{ revoked bool }

func (*mediaHTTPAuthority) ApplicationID() string { return "dsh-video-editor" }
func (*mediaHTTPAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{Token: "synthetic-media-http", Account: protocol.Account{ID: "owner", Active: true, Role: "user"}}, nil
}
func (a *mediaHTTPAuthority) Introspect(context.Context, string) (client.Session, error) {
	if a.revoked {
		return client.Session{}, &client.Error{Status: 401, Code: "unauthorized"}
	}
	sum := sha256.Sum256([]byte("synthetic-media-http"))
	return client.Session{Account: protocol.Account{ID: "owner", Active: true, Role: "user"}, ID: hex.EncodeToString(sum[:]), Expires: time.Now().Add(time.Hour).Unix()}, nil
}
func (a *mediaHTTPAuthority) Revoke(context.Context, string) error { a.revoked = true; return nil }
func TestActualNativeMediaHTTPUploadAndConditionalVariantWithSyntheticCoreAuthority(t *testing.T) {
	s, h, controller, manager, fixture := intakeControllerFixture(t)
	ctx := context.Background()
	_, _, image := sourceForNativeUpload(t, h, fixture.config.Originals)
	mux := http.NewServeMux()
	(httpapi.ProjectAssets{Submitter: controller, Records: s.Projects, Variants: ProjectAssetVariants{Store: s, Originals: fixture.config.Originals, Artifacts: fixture.config.Artifacts, Journal: fixture.config.Journal}, UploadTemporaryRoot: fixture.config.TemporaryRoot}).Install(mux)
	authority := &mediaHTTPAuthority{}
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := host.Handler(mux)
	call := func(method, path string, body io.Reader, kind string, cookies []*http.Cookie, csrf string, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "http://127.0.0.1:9363"+path, body)
		request.Header.Set("Origin", "http://127.0.0.1:9363")
		request.Header.Set("Content-Type", kind)
		request.Header.Set("X-CSRF-Token", csrf)
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	login := call("POST", "/v1/app/login", strings.NewReader("{}"), "application/json", nil, "", nil)
	if login.Code != 200 {
		t.Fatal(login.Code, login.Body.String())
	}
	state := login.Result().Cookies()[0]
	session := call("POST", "/v1/app/session", strings.NewReader(`{"ticket":"code","state":"`+state.Value+`"}`), "application/json", []*http.Cookie{state}, "", nil)
	if session.Code != 200 {
		t.Fatal(session.Code, session.Body.String())
	}
	cookies := []*http.Cookie{}
	csrf := ""
	for _, cookie := range session.Result().Cookies() {
		if cookie.MaxAge >= 0 {
			cookies = append(cookies, cookie)
		}
		if strings.HasSuffix(cookie.Name, "_csrf") {
			csrf = cookie.Value
		}
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "upload", "filename": "中文新图.png"}))
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(image); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	response := call("POST", "/v1/video-editor/projects/"+h.plan.Project+"/assets", body, writer.FormDataContentType(), cookies, csrf, nil)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var accepted struct {
		ID   string `json:"id"`
		Name string `json:"displayName"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &accepted); err != nil || accepted.ID == "" || accepted.Name != "中文新图" {
		t.Fatal(accepted, err)
	}
	var task string
	if err = s.db.QueryRow(`SELECT task_id FROM video_media_dispatches WHERE asset_id=?`, accepted.ID).Scan(&task); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = manager.Wait(wait, "owner", h.plan.Project, task)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/video-editor/projects/" + h.plan.Project + "/assets/" + accepted.ID + "/thumbnail"
	whole := call("GET", path, nil, "", cookies, "", nil)
	if whole.Code != 200 || whole.Header().Get("Cache-Control") != "no-store" || whole.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(whole.Code, whole.Body.String())
	}
	sum := sha256.Sum256(whole.Body.Bytes())
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	if whole.Header().Get("ETag") != etag {
		t.Fatal(whole.Header())
	}
	ranged := call("GET", path, nil, "", cookies, "", map[string]string{"Range": "bytes=0-16"})
	if ranged.Code != 206 || !bytes.Equal(ranged.Body.Bytes(), whole.Body.Bytes()[:17]) {
		t.Fatal(ranged.Code, ranged.Header())
	}
	conditional := call("GET", path, nil, "", cookies, "", map[string]string{"If-None-Match": etag})
	if conditional.Code != 304 || conditional.Body.Len() != 0 {
		t.Fatal(conditional.Code, conditional.Body.String())
	}
	head := call("HEAD", path, nil, "", cookies, "", nil)
	if head.Code != 200 || head.Body.Len() != 0 {
		t.Fatal(head.Code, head.Body.String())
	}
	library, err := fixture.config.Originals.(*assets.Store).UploadLibrary(ctx, "owner", assets.Upload{RequestID: "http-copy-source", Filename: "from-library.png", MIME: "image/png", Data: image, MaxBytes: 200 << 20})
	if err != nil {
		t.Fatal(err)
	}
	copied := call("POST", "/v1/video-editor/projects/"+h.plan.Project+"/assets/import", strings.NewReader(`{"assetIds":["`+library.ID+`"]}`), "application/json", cookies, csrf, nil)
	if copied.Code != 200 {
		t.Fatal(copied.Code, copied.Body.String())
	}
	var imported struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err = json.Unmarshal(copied.Body.Bytes(), &imported); err != nil || len(imported.Items) != 1 || imported.Items[0].ID == library.ID {
		t.Fatal(imported, err)
	}
	if err = s.db.QueryRow(`SELECT task_id FROM video_media_dispatches WHERE asset_id=?`, imported.Items[0].ID).Scan(&task); err != nil {
		t.Fatal(err)
	}
	wait, cancel = context.WithTimeout(ctx, 30*time.Second)
	err = manager.Wait(wait, "owner", h.plan.Project, task)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	rejected := call("POST", "/v1/video-editor/projects/"+h.plan.Project+"/assets/import", strings.NewReader(`{"assetIds":["foreign-or-missing"]}`), "application/json", cookies, csrf, nil)
	if rejected.Code != 422 {
		t.Fatal(rejected.Code, rejected.Body.String())
	}
	authority.revoked = true
	denied := call("GET", path, nil, "", cookies, "", map[string]string{"If-None-Match": etag})
	if denied.Code != 401 || denied.Body.Len() == whole.Body.Len() {
		t.Fatal("revoked conditional read bypassed identity", denied.Code)
	}
	if fixture.renderer.calls.Load() != 2 {
		t.Fatal("HTTP reads executed renderer", fixture.renderer.calls.Load())
	}
}
