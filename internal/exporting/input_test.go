package exporting

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExportPublicInputUsesOriginalDefaultsAndRequiredFields(t *testing.T) {
	input, err := ParsePreview(json.RawMessage(`{"expectedRevision":2}`))
	if err != nil || input.Preset != "1080p30" || input.Expected != 2 || input.StartUS != 0 || input.EndUS != nil {
		t.Fatal(input, err)
	}
	for _, raw := range []string{`null`, `[]`, `{}`, `{"expectedRevision":null}`, `{"expectedRevision":0,"preset":null}`, `{"expectedRevision":0,"startUs":null}`} {
		if _, err := ParsePreview(json.RawMessage(raw)); err == nil {
			t.Fatal("invalid public input admitted", raw)
		}
	}
	raw := `{"expectedRevision":2,"requestId":"render-request","previewFingerprint":"` + strings.Repeat("a", 64) + `"}`
	create, err := ParseCreate(json.RawMessage(raw))
	if err != nil || create.Preset != "1080p30" {
		t.Fatal(create, err)
	}
	if _, err := ParseCreate(json.RawMessage(`{"expectedRevision":2,"requestId":"render-request"}`)); err == nil {
		t.Fatal("missing source fingerprint admitted")
	}
}
