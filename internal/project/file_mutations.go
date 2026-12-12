package project

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var fileIdentity = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var renderIdentity = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var fileFields = []string{"video_file_rename", "video_file_removal"}

// These exact inactive nullable Source fields predate the Go canonical writer.
// Unknown nulls are never discarded, and foreign non-null commands are rejected.
var inactiveSourceFields = []string{"visual_upload", "visual_evidence", "visual_review_project", "visual_project_removal", "visual_conversation_project"}

type FileMutation struct {
	Project     string
	DisplayName *string
	RenderID    *string
}

func fileInvalid() error {
	return fault.New(422, "invalid_reference_kind", "剪辑原件变更范围无效")
}
func fileDecode(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return fileInvalid()
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fileInvalid()
	}
	return nil
}
func FileMutationChange(request, asset string, expected int64, scope FileMutation) (assets.ReferenceChange, error) {
	if scope.DisplayName != nil && scope.RenderID != nil {
		return assets.ReferenceChange{}, fileInvalid()
	}
	key, kind := "video_file_removal", "file-removal"
	var value any = struct {
		Project string  `json:"project_id"`
		Render  *string `json:"render_id"`
	}{scope.Project, scope.RenderID}
	if scope.DisplayName != nil {
		key, kind = "video_file_rename", "file-name"
		value = struct {
			Project string `json:"project_id"`
			Name    string `json:"display_name"`
		}{scope.Project, *scope.DisplayName}
	}
	raw, _ := json.Marshal(value)
	return (ReferencePolicy{}).Canonical(assets.ReferenceChange{RequestID: request, Kind: kind, ResourceID: asset, Expected: expected, Assets: []string{}, ProviderFields: map[string]json.RawMessage{key: raw}})
}
func ParseFileMutation(c assets.ReferenceChange) (FileMutation, error) {
	var scope FileMutation
	if len(c.ProviderFields) != 1 {
		return scope, fileInvalid()
	}
	if c.Kind == "file-name" {
		raw, ok := c.ProviderFields["video_file_rename"]
		if !ok {
			return scope, fileInvalid()
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 {
			return scope, fileInvalid()
		}
		var value struct {
			Project string  `json:"project_id"`
			Name    *string `json:"display_name"`
		}
		if fileDecode(raw, &value) != nil || !fileIdentity.MatchString(value.Project) || value.Name == nil || !utf8.ValidString(*value.Name) || utf8.RuneCountInString(*value.Name) < 1 || utf8.RuneCountInString(*value.Name) > 255 {
			return scope, fileInvalid()
		}
		scope.Project, scope.DisplayName = value.Project, value.Name
	} else if c.Kind == "file-removal" {
		raw, ok := c.ProviderFields["video_file_removal"]
		if !ok {
			return scope, fileInvalid()
		}
		var value struct {
			Project string  `json:"project_id"`
			Render  *string `json:"render_id"`
		}
		if fileDecode(raw, &value) != nil || !fileIdentity.MatchString(value.Project) || value.Render != nil && !renderIdentity.MatchString(*value.Render) {
			return scope, fileInvalid()
		}
		scope.Project, scope.RenderID = value.Project, value.Render
	} else {
		return scope, fileInvalid()
	}
	return scope, nil
}
func parseVideoReference(raw json.RawMessage) (assets.ReferenceChange, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return assets.ReferenceChange{}, fileInvalid()
	}
	for _, key := range []string{"request_id", "resource_kind", "resource_id", "expected_resource_revision", "asset_ids"} {
		if value, present := fields[key]; !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return assets.ReferenceChange{}, fileInvalid()
		}
	}
	for key := range fields {
		if !slices.Contains(append(append([]string{"request_id", "resource_kind", "resource_id", "expected_resource_revision", "asset_ids", "metadata_asset_ids", "carried_asset_ids", "galgame_file_mutation", "galgame_project_removal"}, fileFields...), inactiveSourceFields...), key) {
			return assets.ReferenceChange{}, fileInvalid()
		}
	}
	for _, key := range inactiveSourceFields {
		if value, present := fields[key]; present {
			if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return assets.ReferenceChange{}, fileInvalid()
			}
			delete(fields, key)
		}
	}
	for _, key := range fileFields {
		if bytes.Equal(bytes.TrimSpace(fields[key]), []byte("null")) {
			delete(fields, key)
		}
	}
	canonical, err := json.Marshal(fields)
	if err != nil {
		return assets.ReferenceChange{}, err
	}
	var kind string
	_ = json.Unmarshal(fields["resource_kind"], &kind)
	if kind == "file-name" || kind == "file-removal" {
		return assets.ParseProviderFileReference(canonical, fileFields)
	}
	return assets.ParseBasicReference(canonical)
}
func (p ReferencePolicy) FileMutation(c assets.ReferenceChange) (assets.FileMutationSpec, error) {
	scope, err := ParseFileMutation(c)
	if err != nil {
		return assets.FileMutationSpec{}, err
	}
	if c.Kind == "file-name" {
		return assets.FileMutationSpec{Operation: assets.RenameFile, DisplayName: scope.DisplayName}, nil
	}
	return assets.FileMutationSpec{Operation: assets.RemoveFile}, nil
}

// ValidateFileGuard applies the same project visibility rules to
// original publication and explicit file mutations.
func ValidateFileGuard(guard assets.ProjectFileGuard, err error) error {
	if err == sql.ErrNoRows {
		return fault.New(503, "video_project_unverified", "项目文件范围尚未核验")
	}
	if err != nil {
		return err
	}
	if guard.Deleted {
		return fault.New(404, "not_found", "剪辑项目已删除")
	}
	if guard.Pending {
		return fault.New(409, "video_project_deletion_pending", "剪辑项目正在删除")
	}
	return nil
}

func (p ReferencePolicy) ValidateFileMutation(ctx context.Context, facts assets.FileMutationFacts, c assets.ReferenceChange, a assets.Asset) error {
	scope, err := ParseFileMutation(c)
	if err != nil {
		return err
	}
	if !a.VideoProjectID.Valid || a.VideoProjectID.String != scope.Project || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
		return fault.New(404, "not_found", "剪辑项目素材不存在")
	}
	projection, err := facts.Projection(ctx, "project", scope.Project)
	guard := assets.ProjectFileGuard{Deleted: projection.Deleted, Pending: projection.PendingExisting > 0}
	if err := ValidateFileGuard(guard, err); err != nil {
		return err
	}
	if scope.RenderID != nil {
		receipt, err := facts.WriteReceipt(ctx, assets.VideoProject, strings.ReplaceAll(*scope.RenderID, "-", ""))
		if err == sql.ErrNoRows {
			// Historical exports may predate the publication receipt ledger.
			// Absence must not prevent an explicit removal of this owned project
			// asset; the task adapter checks its output binding and revision.
			return nil
		}
		if err != nil {
			return err
		}
		var rows []map[string]json.RawMessage
		var id string
		if receipt.ProjectID != scope.Project || json.Unmarshal(receipt.Result, &rows) != nil || len(rows) != 1 || json.Unmarshal(rows[0]["id"], &id) != nil || id != a.ID {
			return fault.New(404, "not_found", "成片原件回执不存在")
		}
	}
	return nil
}
