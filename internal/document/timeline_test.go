package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/color"
	"image/png"
	"os"
	"reflect"
	"testing"
)

func TestTimelineAndEmptyFrameMatchPureSourceExamples(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-timeline.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Cases []struct {
			Input    json.RawMessage `json:"input"`
			Expected any             `json:"expected"`
			Invalid  bool            `json:"invalid"`
		} `json:"cases"`
		Frames []struct {
			Color         string `json:"color"`
			Width, Height int
			SHA           string `json:"rgba_sha256"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for index, example := range fixtures.Cases {
		doc, err := Normalize(example.Input)
		if example.Invalid {
			if err == nil {
				t.Errorf("source rejection %d accepted", index)
			}
			continue
		}
		if err != nil {
			t.Errorf("source example %d: %v", index, err)
			continue
		}
		result, err := doc.JSON()
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if json.Unmarshal(result, &value) != nil || !reflect.DeepEqual(value, example.Expected) {
			t.Errorf("source normalized example %d differs", index)
		}
	}
	for _, example := range fixtures.Frames {
		input, _ := json.Marshal(map[string]any{"settings": map[string]any{"backgroundColor": example.Color}})
		doc, err := Normalize(input)
		if err != nil {
			t.Fatal(err)
		}
		data, err := doc.EmptyFrame(0, example.Width, "")
		if err != nil {
			t.Fatal(err)
		}
		image, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if image.Bounds().Dx() != example.Width || image.Bounds().Dy() != example.Height {
			t.Fatal("source frame dimensions differ")
		}
		hash := sha256.New()
		for y := 0; y < example.Height; y++ {
			for x := 0; x < example.Width; x++ {
				pixel := color.NRGBAModel.Convert(image.At(x, y)).(color.NRGBA)
				hash.Write([]byte{pixel.R, pixel.G, pixel.B, pixel.A})
			}
		}
		if hex.EncodeToString(hash.Sum(nil)) != example.SHA {
			t.Fatal("source compositor pixels differ")
		}
	}
}
