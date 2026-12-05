package exporting

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestExportPreflightAndFrozenRequestMatchOriginalOwnerContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-video-export.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Preflight []struct {
			Name     string
			Snapshot struct {
				Document json.RawMessage
				Revision int64
				Assets   []struct {
					ID, Processing string
					Fingerprint    *string
					Revision       int64
				}
			}
			Input    PreviewInput
			Expected json.RawMessage
		}
		Requests []struct {
			Name     string
			Input    Request
			Valid    bool
			Expected json.RawMessage
		}
	}
	if err = json.Unmarshal(raw, &fixture); err != nil || len(fixture.Preflight) != 24 || len(fixture.Requests) != 10 {
		t.Fatal("source oracle missing", err)
	}
	same := func(actual, expected []byte) bool {
		var a, b any
		left := json.NewDecoder(bytes.NewReader(actual))
		left.UseNumber()
		right := json.NewDecoder(bytes.NewReader(expected))
		right.UseNumber()
		return left.Decode(&a) == nil && right.Decode(&b) == nil && reflect.DeepEqual(a, b)
	}
	for _, test := range fixture.Preflight {
		t.Run(test.Name, func(t *testing.T) {
			input := Snapshot{Document: test.Snapshot.Document, Revision: test.Snapshot.Revision}
			for _, asset := range test.Snapshot.Assets {
				fact := AssetFact{ID: asset.ID, Revision: asset.Revision, Processing: asset.Processing, FingerprintMissing: asset.Fingerprint == nil}
				if asset.Fingerprint != nil {
					fact.Fingerprint = *asset.Fingerprint
				}
				input.Assets = append(input.Assets, fact)
			}
			result, err := Preflight(input, test.Input)
			if err != nil {
				t.Fatal(err)
			}
			actual, _ := json.Marshal(result)
			if !same(actual, test.Expected) {
				t.Fatalf("source preflight differs\ngot %s\nwant %s", actual, test.Expected)
			}
		})
	}
	for _, test := range fixture.Requests {
		t.Run(test.Name, func(t *testing.T) {
			err := test.Input.Validate()
			if (err == nil) != test.Valid {
				t.Fatal("source frozen request differs", err)
			}
			if err != nil {
				return
			}
			actual, err := test.Input.Bytes()
			if err != nil || !same(actual, test.Expected) {
				t.Fatal(string(actual), string(test.Expected), err)
			}
		})
	}
}
