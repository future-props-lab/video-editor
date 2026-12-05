package contracts

import (
	"path"
	"strings"
	"unicode"
)

// DefaultAssetDisplayName preserves the original Video upload/local-copy rule.
// OriginalFilename stays unchanged; this only chooses the business label.
func DefaultAssetDisplayName(filename string) string {
	cleaned := strings.TrimFunc(filename, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
	base := path.Base(filename)
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return cleaned
	}
	extension := base[dot:]
	if len(cleaned) <= len(extension) || !strings.EqualFold(cleaned[len(cleaned)-len(extension):], extension) {
		return cleaned
	}
	stripped := strings.TrimFunc(cleaned[:len(cleaned)-len(extension)], func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
	if stripped == "" {
		return cleaned
	}
	return stripped
}
