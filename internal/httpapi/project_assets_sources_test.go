package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProjectAssetSourcesRequireIdentityBeforeAnyPort(t *testing.T) {
	mux := http.NewServeMux()
	(ProjectAssets{}).Install(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/v1/video-editor/import-sources", nil))
	if response.Code != 401 {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestProjectAssetVariantRoutesAuthenticateBeforeAnyPort(t *testing.T) {
	mux := http.NewServeMux()
	(ProjectAssets{}).Install(mux)
	for _, variant := range []string{"proxy", "thumbnail", "waveform"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", "/v1/video-editor/projects/project/assets/asset/"+variant, nil))
		if response.Code != 401 {
			t.Fatal(variant, response.Code, response.Body.String())
		}
	}
}
