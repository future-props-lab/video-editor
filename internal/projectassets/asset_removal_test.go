package projectassets

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestSourceTimelineFileRemoval(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-asset-removal.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name           string
			Document       json.RawMessage
			Valid, Changed bool
			Expected       json.RawMessage
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Cases) != 9 {
		t.Fatal("invalid oracle")
	}
	decode := func(raw []byte) any {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		d.Decode(&v)
		return v
	}
	for _, v := range fixture.Cases {
		t.Run(v.Name, func(t *testing.T) {
			original := append([]byte{}, v.Document...)
			got, changed, err := RemoveAssetPlacement(v.Document, "asset")
			if !v.Valid {
				if err == nil {
					t.Fatal("removed live source")
				}
				return
			}
			if err != nil || changed != v.Changed || !reflect.DeepEqual(decode(got), decode(v.Expected)) {
				t.Fatal(string(got), string(v.Expected), changed, err)
			}
			if !bytes.Equal(original, v.Document) {
				t.Fatal("mutated input")
			}
		})
	}
}
