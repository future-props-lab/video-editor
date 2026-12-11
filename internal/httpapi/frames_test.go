package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

type frameStubExtractor struct {
	calls  int
	owner  string
	asset  string
	output string
}

func (s *frameStubExtractor) Extract(_ context.Context, owner, asset string, body projectassets.FrameRequest) ([]byte, string, string, error) {
	s.calls++
	s.owner, s.asset, s.output = owner, asset, body.Output
	return []byte("synthetic-zip"), "application/zip", "frames.zip", nil
}

func framesHost(t *testing.T, extractor FrameExtraction) (http.Handler, []*http.Cookie, string) {
	t.Helper()
	mux := http.NewServeMux()
	(AssetFrames{Extractor: extractor}).Install(mux)
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: &ingestTestAuthority{}, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := host.Handler(mux)
	login := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/app/login", strings.NewReader("{}"))
	login.Header.Set("Origin", "http://127.0.0.1:9363")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, login)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	state := w.Result().Cookies()[0]
	session := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/app/session", strings.NewReader(`{"ticket":"code","state":"`+state.Value+`"}`))
	session.Header.Set("Origin", "http://127.0.0.1:9363")
	session.AddCookie(state)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, session)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookies := []*http.Cookie{}
	csrf := ""
	for _, cookie := range w.Result().Cookies() {
		if cookie.MaxAge >= 0 {
			cookies = append(cookies, cookie)
		}
		if strings.HasSuffix(cookie.Name, "_csrf") {
			csrf = cookie.Value
		}
	}
	return handler, cookies, csrf
}

func TestAssetFramesRouteRequiresSessionAndExtracts(t *testing.T) {
	extractor := &frameStubExtractor{}
	handler, cookies, csrf := framesHost(t, extractor)
	request := func(body string, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/files/asset/frames", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if signed {
			r.Header.Set("Origin", "http://127.0.0.1:9363")
			r.Header.Set("X-CSRF-Token", csrf)
			for _, cookie := range cookies {
				r.AddCookie(cookie)
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request(`{"positions_ms":[0]}`, false); w.Code != 401 || extractor.calls != 0 {
		t.Fatal("anonymous extraction", w.Code, extractor.calls)
	}
	w := request(`{"positions_ms":[0,1000],"max_width":128,"output":"zip"}`, true)
	if w.Code != 200 || extractor.calls != 1 || extractor.owner != "owner" || extractor.asset != "asset" || extractor.output != "zip" {
		t.Fatal(w.Code, w.Body.String(), extractor)
	}
	if w.Header().Get("Content-Type") != "application/zip" || !strings.Contains(w.Header().Get("Content-Disposition"), "frames.zip") || w.Body.String() != "synthetic-zip" {
		t.Fatal(w.Header(), w.Body.String())
	}
	if w := request(`{"positions_ms":[0],"unknown":true}`, true); w.Code != 422 || extractor.calls != 1 {
		t.Fatal("unknown field accepted", w.Code)
	}
}
