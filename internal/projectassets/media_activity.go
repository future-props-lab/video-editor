package projectassets

// MediaBlocker is an internal provider fact, not a client permission or a task
// execution handle. It never carries nonce, frozen bytes or private paths.
type MediaBlocker struct {
	TaskID          string `json:"task_id"`
	AssetID         string `json:"asset_id,omitempty"`
	Status          string `json:"status"`
	ControllerPhase string `json:"controller_phase,omitempty"`
	Native          bool   `json:"native"`
}
