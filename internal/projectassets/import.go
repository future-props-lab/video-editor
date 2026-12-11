// Package projectassets owns Video's project-original contracts and ingestion
// ports. Original byte custody remains with the injected Assets component.
package projectassets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var assetID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type CopyQuery struct {
	IDs []string `json:"asset_ids"`
}

// ParseImport preserves the public alias/ignored extras, then applies the
// original private VideoCopyQuery validation before any intent is reserved.
func ParseImport(raw []byte) (CopyQuery, error) {
	var input map[string]json.RawMessage
	if json.Unmarshal(raw, &input) != nil || input == nil {
		return CopyQuery{}, invalidImport()
	}
	var ids []string
	if json.Unmarshal(input["assetIds"], &ids) != nil {
		return CopyQuery{}, invalidImport()
	}
	return CanonicalCopy(ids)
}
func CanonicalCopy(ids []string) (CopyQuery, error) {
	if len(ids) < 1 || len(ids) > 100 {
		return CopyQuery{}, invalidImport()
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	for i, id := range sorted {
		if !assetID.MatchString(id) || i > 0 && sorted[i-1] == id {
			return CopyQuery{}, invalidImport()
		}
	}
	return CopyQuery{sorted}, nil
}
func (q CopyQuery) Digest() (string, error) {
	canonical, err := CanonicalCopy(q.IDs)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func invalidImport() error { return fault.New(422, "invalid_asset", "有素材不可导入") }
