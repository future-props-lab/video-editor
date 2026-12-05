package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestSourceAssetPatchTypedAndAbsentNullRules(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-asset-patch.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Python, Pydantic string
		Cases            []struct {
			Name     string
			Input    json.RawMessage
			Valid    bool
			Expected json.RawMessage
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || fixture.Python != "3.13.15" || fixture.Pydantic != "2.14.4" || len(fixture.Cases) != 109 {
		t.Fatal("invalid oracle")
	}
	decode := func(raw []byte) any {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		if d.Decode(&v) != nil {
			t.Fatal("bad JSON")
		}
		return v
	}
	for _, v := range fixture.Cases {
		t.Run(v.Name, func(t *testing.T) {
			got, err := ParseAssetPatch(v.Input)
			if !v.Valid {
				if err == nil {
					t.Fatal("accepted invalid")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := got.JSON()
			if err != nil || !reflect.DeepEqual(decode(raw), decode(v.Expected)) {
				t.Fatal(string(raw), string(v.Expected), err)
			}
		})
	}
}
