package exporting

import "encoding/json"

// ExportTask mirrors the existing public task read model. No dispatch body,
// original path or live execution handle is exposed by these read routes.
type Task struct {
	ID            string          `json:"id"`
	ProjectID     string          `json:"projectId"`
	RequestID     string          `json:"requestId"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	Progress      int             `json:"progress"`
	OutputAssetID *string         `json:"outputAssetId"`
	Error         *string         `json:"error"`
	Detail        json.RawMessage `json:"resultDetail"`
	Revision      int64           `json:"revision"`
	Created       string          `json:"createdAt"`
	Updated       string          `json:"updatedAt"`
}
