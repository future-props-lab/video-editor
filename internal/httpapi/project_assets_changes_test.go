package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProjectAssetChangeRoutesAuthenticateBeforeReadingOrMutating(t *testing.T) {
	mux := http.NewServeMux()
	(ProjectAssets{}).Install(mux)
	for _, method := range []string{"PATCH", "DELETE"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/v1/video-editor/projects/project/assets/asset", strings.NewReader(`not-json`)))
		if w.Code != 401 {
			t.Fatal(method, w.Code, w.Body.String())
		}
	}
}
