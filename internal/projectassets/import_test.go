package projectassets

import (
	_ "embed"
	"encoding/json"
	"slices"
	"testing"
)

//go:embed testdata/source-oracles.json
var sourceOracle []byte

func TestProjectAssetImportMatchesActualPythonModels(t *testing.T) {
	var oracle struct {
		Imports []struct {
			Input    json.RawMessage `json:"input"`
			Accepted bool            `json:"accepted"`
			IDs      []string        `json:"ids"`
			SHA      string          `json:"sha256"`
		}
		Filenames []struct {
			Name    string
			Allowed bool
		}
		Extensions []string
	}
	if err := json.Unmarshal(sourceOracle, &oracle); err != nil {
		t.Fatal(err)
	}
	for index, row := range oracle.Imports {
		query, err := ParseImport(row.Input)
		if (err == nil) != row.Accepted {
			t.Fatal(index, string(row.Input), row.Accepted, err)
		}
		if err != nil {
			continue
		}
		digest, err := query.Digest()
		if err != nil || !slices.Equal(query.IDs, row.IDs) || digest != row.SHA {
			t.Fatal(index, query, digest, row, err)
		}
	}
	for _, row := range oracle.Filenames {
		if actual := EditableFilename(row.Name); actual != row.Allowed {
			t.Fatal(row.Name, actual, row.Allowed)
		}
	}
	var rules struct{ Extensions []string }
	if err := json.Unmarshal(sourceRules, &rules); err != nil || !slices.Equal(rules.Extensions, oracle.Extensions) {
		t.Fatal("generated extension contract drift", err)
	}
}
func TestCopyCanonicalizationDoesNotMutateCallerIDs(t *testing.T) {
	ids := []string{"z", "a"}
	query, err := CanonicalCopy(ids)
	if err != nil {
		t.Fatal(err)
	}
	query.IDs[0] = "changed"
	if ids[0] != "z" || ids[1] != "a" {
		t.Fatal("caller ids mutated")
	}
}
func TestSourceApplicationPreservesOriginalPrecedence(t *testing.T) {
	for _, row := range []struct{ visual, galgame, want string }{{"visual", "galgame", "galgame-workshop"}, {"visual", "", "visual-workshop"}, {"", "", "file-library"}} {
		if got := SourceApplication(row.visual, row.galgame); got != row.want {
			t.Fatal(row, got)
		}
	}
}
