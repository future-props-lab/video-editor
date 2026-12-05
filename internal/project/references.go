package project

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-kit/fault"
)

type ReferencePolicy struct{ Exports *ExportReferenceScopes }

func (ReferencePolicy) ResourceKinds() []string { return []string{"project", "timeline", "export"} }

func (p ReferencePolicy) Canonical(c assets.ReferenceChange) (assets.ReferenceChange, error) {
	canonical, err := assets.CanonicalBasicReference(c, p.ResourceKinds())
	if err == nil && canonical.Kind == "export" {
		err = p.Exports.checkChange(canonical)
	}
	return canonical, err
}
func (ReferencePolicy) Parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	return assets.ParseBasicReference(raw)
}
func (p ReferencePolicy) ValidateAsset(c assets.ReferenceChange, a assets.Asset) error {
	if c.Kind == "export" {
		return p.Exports.validate(c, a)
	}
	if a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid || a.VideoProjectID.Valid && a.VideoProjectID.String != c.ResourceID {
		return fault.New(422, "video_asset_scope", "素材不属于当前剪辑项目")
	}
	return nil
}
