package contracts

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestDefaultAssetDisplayNameMatchesArchivedSource(t *testing.T) {
	raw, err := os.ReadFile("asset_display_name_oracles.json")
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Version string `json:"python_version"`
		Cases   []struct {
			Filename string `json:"filename"`
			Name     string `json:"display_name"`
		}
	}
	if err = json.Unmarshal(raw, &oracle); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(oracle.Version, "3.13.") {
		t.Fatal("regenerate with the audited isolated Python 3.13 provider runtime", oracle.Version)
	}
	for _, item := range oracle.Cases {
		if got := DefaultAssetDisplayName(item.Filename); got != item.Name {
			t.Errorf("%q got %q want %q", item.Filename, got, item.Name)
		}
	}
}
