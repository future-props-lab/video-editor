package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// OriginalDescription preserves the source ModelOutputDescription's four fields.
// ContentSHA256 identifies the file bytes. Fingerprint identifies the complete
// original description; those two digests must never be interchanged in legacy
// asset_video_file_write_receipts or descriptor-bound private write paths.
type OriginalDescription struct {
	Filename      string `json:"filename"`
	MIMEType      string `json:"mime_type"`
	ByteSize      int64  `json:"byte_size"`
	ContentSHA256 string `json:"content_sha256"`
}

var descriptionMIME = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)
var descriptionSHA = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (d OriginalDescription) Validate() error {
	if !utf8.ValidString(d.Filename) || utf8.RuneCountInString(d.Filename) < 1 || utf8.RuneCountInString(d.Filename) > 255 || d.Filename == "." || strings.ContainsAny(d.Filename, "/\\") || !descriptionMIME.MatchString(d.MIMEType) || d.ByteSize < 1 || !descriptionSHA.MatchString(d.ContentSHA256) {
		return invalidDescription()
	}
	for _, char := range d.Filename {
		if char < 32 {
			return invalidDescription()
		}
	}
	return nil
}
func invalidDescription() error {
	return fault.New(422, "invalid_original_description", "原件描述无效")
}
func (d OriginalDescription) Encoded() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return jsonio.PythonJSONASCIICompact(d)
}
func (d OriginalDescription) Fingerprint() (string, error) {
	encoded, err := d.Encoded()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), nil
}
func ParseOriginalDescription(raw []byte) (OriginalDescription, error) {
	var result OriginalDescription
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 4 {
		return result, invalidDescription()
	}
	for _, key := range []string{"filename", "mime_type", "byte_size", "content_sha256"} {
		value, exists := fields[key]
		if !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return result, invalidDescription()
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil {
		return result, invalidDescription()
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return result, invalidDescription()
	}
	return result, result.Validate()
}
