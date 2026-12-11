package projectassets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

func TestMediaFormatComesFromVerifiedContainerNotFilename(t *testing.T) {
	for _, row := range []struct {
		name, extension, kind, want string
		body                        []byte
	}{
		{"wav", ".wav", "audio", "wav", []byte("RIFF0000WAVEfmt ")},
		{"renamed-wav", ".mp3", "audio", "", []byte("RIFF0000WAVEfmt ")},
		{"aac", ".aac", "audio", "aac", []byte{0xff, 0xf1, 0x50, 0x80}},
		{"renamed-aac", ".mp3", "audio", "", []byte{0xff, 0xf1, 0x50, 0x80}},
		{"mp3", ".mp3", "audio", "mp3", []byte{0xff, 0xfb, 0x90, 0x00}},
		{"unknown-font", ".otf", "font", "invalid", []byte("unknown")},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "original")
			if err := os.WriteFile(path, row.body, 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			format, err := validatedMediaFormat(mediafile.Info{Extension: row.extension, Kind: row.kind, Bytes: int64(len(row.body))}, file)
			valid := row.want != "" && row.want != "invalid"
			if valid && (err != nil || format != row.want) || !valid && err == nil {
				t.Fatal(row.name, format, err)
			}
		})
	}
}
func TestMediaUncertaintyPrecedesCancelledCause(t *testing.T) {
	for _, cause := range []error{context.Canceled, errors.Join(context.Canceled, process.ErrDuplexCleanup)} {
		err := PreserveMediaUncertainty(cause)
		if !MediaUnconfirmed(err) || !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if MediaUnconfirmed(context.Canceled) {
		t.Fatal("normal confirmed cancellation was relabeled unknown")
	}
}
