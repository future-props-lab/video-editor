package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVideoExportRoutesRejectUnauthenticatedRequestsBeforeAnyPort(t *testing.T) {
	mux := http.NewServeMux()
	(VideoExports{}).Install(mux)
	for _, route := range []struct{ method, path string }{{"GET", "/v1/video-editor/projects/project/renders"}, {"GET", "/v1/video-editor/projects/project/renders/task"}, {"POST", "/v1/video-editor/projects/project/renders/preflight"}, {"POST", "/v1/video-editor/projects/project/renders"}, {"POST", "/v1/video-editor/projects/project/renders/task/cancel"}} {
		request := httptest.NewRequest(route.method, route.path, strings.NewReader(`{"expectedRevision":0}`))
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != 401 {
			t.Fatal("private render port reached before application identity", route, response.Code, response.Body.String())
		}
	}
}
