package project

import (
	"encoding/hex"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ExportReferenceScopes contains service-created preparation context, not a
// second task ledger. It is never decoded from a client envelope or persisted
// as execution authority; accepted pin receipts recover through their owner.
type ExportReferenceScopes struct {
	mu       sync.RWMutex
	bindings map[string]*exportReferenceBinding
}
type exportReferenceBinding struct {
	owner, project, digest string
	files                  map[string]string
}

func NewExportReferenceScopes() *ExportReferenceScopes {
	return &ExportReferenceScopes{bindings: map[string]*exportReferenceBinding{}}
}
func (s *ExportReferenceScopes) Bind(owner, project string, change assets.ReferenceChange, files map[string]string) (func(), error) {
	if s == nil || owner == "" || project == "" || change.Kind != "export" {
		return nil, fault.New(403, "export_reference_scope_required", "导出原件保留缺少可信项目范围")
	}
	canonical, err := assets.CanonicalBasicReference(change, []string{"export"})
	if err != nil {
		return nil, err
	}
	if len(files) != len(canonical.Assets) {
		return nil, fault.New(409, "export_reference_scope_conflict", "冻结原件与导出引用闭包不一致")
	}
	bound := make(map[string]string, len(files))
	for _, id := range canonical.Assets {
		value, exists := files[id]
		decoded, err := hex.DecodeString(value)
		if !exists || err != nil || len(decoded) != 32 || value != strings.ToLower(value) {
			return nil, fault.New(409, "export_reference_scope_conflict", "冻结原件摘要无效")
		}
		bound[id] = value
	}
	digest, err := canonical.Digest()
	if err != nil {
		return nil, err
	}
	binding := &exportReferenceBinding{owner: owner, project: project, digest: digest, files: bound}
	s.mu.Lock()
	if s.bindings == nil {
		s.bindings = map[string]*exportReferenceBinding{}
	}
	if s.bindings[canonical.ResourceID] != nil {
		s.mu.Unlock()
		return nil, fault.New(409, "export_reference_scope_conflict", "导出引用正在准备")
	}
	s.bindings[canonical.ResourceID] = binding
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.bindings[canonical.ResourceID] == binding {
				delete(s.bindings, canonical.ResourceID)
			}
		})
	}, nil
}
func (s *ExportReferenceScopes) checkChange(c assets.ReferenceChange) error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	binding := s.bindings[c.ResourceID]
	s.mu.RUnlock()
	if binding == nil {
		return nil
	} // old accepted receipts remain canonical/readable
	digest, err := c.Digest()
	if err != nil {
		return err
	}
	if digest != binding.digest {
		return fault.New(409, "export_reference_scope_conflict", "导出引用与冻结请求不一致")
	}
	return nil
}
func (s *ExportReferenceScopes) validate(c assets.ReferenceChange, a assets.Asset) error {
	if s == nil {
		return fault.New(403, "export_reference_scope_required", "新导出引用缺少可信准备范围")
	}
	s.mu.RLock()
	binding := s.bindings[c.ResourceID]
	s.mu.RUnlock()
	if binding == nil || binding.owner != a.OwnerID {
		return fault.New(403, "export_reference_scope_required", "新导出引用缺少可信准备范围")
	}
	if _, exists := binding.files[a.ID]; !exists {
		return fault.New(409, "export_reference_scope_conflict", "素材不属于冻结导出")
	}
	if !a.VideoProjectID.Valid || a.VideoProjectID.String != binding.project || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
		return fault.New(422, "video_asset_scope", "素材不属于当前剪辑项目")
	}
	return nil
}
