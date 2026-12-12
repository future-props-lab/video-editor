package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type ingestTestAuthority struct{ revoked bool }

func (*ingestTestAuthority) ApplicationID() string { return "dsh-video-editor" }
func (*ingestTestAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{Token: "synthetic-video-session", Account: protocol.Account{ID: "owner", Role: "user", Active: true}}, nil
}
func (a *ingestTestAuthority) Introspect(context.Context, string) (client.Session, error) {
	if a.revoked {
		return client.Session{}, &client.Error{Status: 401, Code: "unauthorized", Detail: "synthetic revoked session"}
	}
	sum := sha256.Sum256([]byte("synthetic-video-session"))
	return client.Session{Account: protocol.Account{ID: "owner", Role: "user", Active: true}, ID: hex.EncodeToString(sum[:]), Expires: time.Now().Add(time.Hour).Unix()}, nil
}
func (a *ingestTestAuthority) Revoke(context.Context, string) error { a.revoked = true; return nil }

func signedVideoHost(t *testing.T, mux *http.ServeMux, authority *ingestTestAuthority) (http.Handler, []*http.Cookie, string) {
	t.Helper()
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32))})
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
