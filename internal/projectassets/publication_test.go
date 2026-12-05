package projectassets

import (
	"encoding/json"
	"testing"
)

func TestOriginalWriteReceiptPreservesSourceNaiveDatesAndStrictIntegers(t *testing.T) {
	raw := []byte(`[{"id":"source-original","original_filename":"中文.png","mime_type":"image/png","media_kind":"image","byte_size":9007199254740993,"revision":0,"display_name":"","created_at":"2026-12-04T10:11:12.123456"}]`)
	originals, err := ParseOriginals(raw, 1)
	if err != nil || originals[0].ByteSize != 9007199254740993 {
		t.Fatal(originals, err)
	}
	for _, field := range []string{"byte_size", "revision", "display_name"} {
		var values []map[string]json.RawMessage
		if err = json.Unmarshal(raw, &values); err != nil {
			t.Fatal(err)
		}
		values[0][field] = json.RawMessage("null")
		altered, _ := json.Marshal(values)
		if _, err = ParseOriginals(altered, 1); err == nil {
			t.Fatal("null required source field accepted", field)
		}
	}
	var values []map[string]json.RawMessage
	if err = json.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	delete(values[0], "revision")
	altered, _ := json.Marshal(values)
	if _, err = ParseOriginals(altered, 1); err == nil {
		t.Fatal("missing strict revision accepted")
	}
	duplicate := append(append([]byte("["), raw[1:len(raw)-1]...), ',')
	duplicate = append(duplicate, raw[1:]...)
	if _, err = ParseOriginals(duplicate, 2); err == nil {
		t.Fatal("duplicate output identities accepted")
	}
}
