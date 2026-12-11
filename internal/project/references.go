package project

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ReferencePolicy struct{ Exports *ExportReferenceScopes }

func (ReferencePolicy) ResourceKinds() []string {
	return []string{"project", "timeline", "export", "file-name", "file-removal"}
}

func (p ReferencePolicy) Canonical(c assets.ReferenceChange) (assets.ReferenceChange, error) {
	if c.Kind == "file-name" || c.Kind == "file-removal" {
		canonical, err := assets.CanonicalProviderFileReference(c, fileFields)
		if err != nil {
			return canonical, err
		}
		scope, err := ParseFileMutation(canonical)
		if err != nil {
			return canonical, err
		}
		if canonical.Kind == "file-removal" {
			canonical.ProviderFields["video_file_removal"], err = json.Marshal(struct {
				Project string  `json:"project_id"`
				Render  *string `json:"render_id"`
			}{scope.Project, scope.RenderID})
			if err != nil {
				return canonical, err
			}
		}
		return canonical, nil
	}
	canonical, err := assets.CanonicalBasicReference(c, p.ResourceKinds())
	if err == nil && canonical.Kind == "export" {
		err = p.Exports.checkChange(canonical)
	}
	return canonical, err
}
func (ReferencePolicy) Parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	return parseVideoReference(raw)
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
