package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProjectAssetRetryRequiresIdentityBeforeAnyPort(t *testing.T) {
	mux := http.NewServeMux()
	(ProjectAssets{}).Install(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/v1/video-editor/projects/project/assets/asset/proxy/retry", nil))
	if w.Code != 401 {
		t.Fatal(w.Code, w.Body.String())
	}
}
