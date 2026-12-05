package contracts

import (
	_ "embed"
	"encoding/json"
	"testing"
)

//go:embed testdata/asset-description-oracles.json
var descriptionOracle []byte

func TestOriginalDescriptionMatchesActualSourceFingerprint(t *testing.T) {
	var oracle struct {
		Cases []struct {
			Input                json.RawMessage
			Accepted             bool
			Encoded, Fingerprint string
		}
	}
	if err := json.Unmarshal(descriptionOracle, &oracle); err != nil {
		t.Fatal(err)
	}
	for index, row := range oracle.Cases {
		description, err := ParseOriginalDescription(row.Input)
		if (err == nil) != row.Accepted {
			t.Fatal(index, string(row.Input), row.Accepted, err)
		}
		if err != nil {
			continue
		}
		encoded, err := description.Encoded()
		if err != nil || string(encoded) != row.Encoded {
			t.Fatal("source bytes differ", index, string(encoded), row.Encoded, err)
		}
		fingerprint, err := description.Fingerprint()
		if err != nil || fingerprint != row.Fingerprint {
			t.Fatal("source descriptor fingerprint differs", index, fingerprint, row.Fingerprint, err)
		}
		if fingerprint == description.ContentSHA256 {
			t.Fatal("descriptor fingerprint confused with content SHA")
		}
	}
}
