package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Keep the provider's frozen public API inventory visible during migration.
// This is coverage of installed routes; business/browser tests verify behavior.
func TestAllPublishedVideoRoutesAreInstalled(t *testing.T) {
	raw, err := os.ReadFile("../../contracts/source-openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err = json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(Projects{}).Install(mux)
	(Reads{}).Install(mux)
	(Timeline{}).Install(mux)
	(VideoExports{}).Install(mux)
	(ProjectAssets{}).Install(mux)
	(ProjectTaskReads{}).Install(mux)
	(Analysis{}).Install(mux)
	(ProfessionalTasks{}).Install(mux)
	(PreviewRenders{}).Install(mux)
	(ProjectSnapshots{}).Install(mux)
	(ProjectFolder{}).Install(mux)
	params := regexp.MustCompile(`\{[^}]+\}`)
	count := 0
	for path, operations := range contract.Paths {
		if !strings.HasPrefix(path, "/v1/video-editor/") {
			continue
		}
		for method := range operations {
			method = strings.ToUpper(method)
			if method != "GET" && method != "POST" && method != "PATCH" && method != "DELETE" {
				continue
			}
			count++
			_, pattern := mux.Handler(httptest.NewRequest(method, params.ReplaceAllString(path, "id"), nil))
			if pattern == "" {
				t.Errorf("missing %s %s", method, path)
			}
		}
	}
	if count < 30 {
		t.Fatal("source route inventory unexpectedly empty", count)
	}
}
