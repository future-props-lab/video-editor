package document

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestOperationBatchMatchesOriginalProviderResults(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-operations.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                                 string
		Document, Body, Operations, Expected json.RawMessage
		Invalid                              bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	equal := func(a, b []byte) bool {
		var x, y any
		if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
			return false
		}
		return reflect.DeepEqual(x, y)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			batch, err := DecodeBatch(c.Body)
			if err != nil {
				if c.Invalid {
					return
				}
				t.Fatal(err)
			}
			before, err := batch.OperationsJSON()
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Operations) > 0 && !equal(before, c.Operations) {
				t.Fatalf("command normalization\nactual %s\nexpected %s", before, c.Operations)
			}
			doc, err := Normalize(c.Document)
			if err != nil {
				t.Fatal(err)
			}
			result, err := doc.Apply(batch)
			if c.Invalid {
				if err == nil {
					t.Fatal("invalid source edit accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			actual, err := result.JSON()
			if err != nil {
				t.Fatal(err)
			}
			if !equal(actual, c.Expected) {
				t.Fatalf("edit result differs\nactual %s\nexpected %s", actual, c.Expected)
			}
			after, _ := batch.OperationsJSON()
			if string(before) != string(after) {
				t.Fatal("edit mutated command/receipt input")
			}
		})
	}
}
