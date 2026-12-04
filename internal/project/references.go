package project

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-kit/fault"
)

type ReferencePolicy struct{}

func (ReferencePolicy) ResourceKinds() []string { return []string{"project", "timeline"} }

func (ReferencePolicy) Canonical(c assets.ReferenceChange) (assets.ReferenceChange, error) {
	return assets.CanonicalBasicReference(c, []string{"project", "timeline"})
}
func (ReferencePolicy) Parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	return assets.ParseBasicReference(raw)
}
func (ReferencePolicy) ValidateAsset(c assets.ReferenceChange, a assets.Asset) error {
	if a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid || a.VideoProjectID.Valid && a.VideoProjectID.String != c.ResourceID {
		return fault.New(422, "video_asset_scope", "素材不属于当前剪辑项目")
	}
	return nil
}
