package project

import "encoding/json"

// SnapshotImport carries the provider's durable import decision. HTTP exposes
// only Project and the legacy warning list; private hashes remain internal.
type SnapshotImport struct {
	Project  Project           `json:"project"`
	Document json.RawMessage   `json:"document"`
	Assets   []string          `json:"asset_ids"`
	Hashes   map[string]string `json:"hashes"`
}
