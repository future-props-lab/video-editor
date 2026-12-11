package projectassets

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type IntakeInput struct {
	Upload *contracts.OriginalDescription
	Copy   *CopyQuery
}
type IntakePlan struct {
	ID      string                         `json:"id"`
	Owner   string                         `json:"owner"`
	Project string                         `json:"project"`
	Action  string                         `json:"action"`
	Upload  *contracts.OriginalDescription `json:"upload,omitempty"`
	Copy    *CopyQuery                     `json:"copy,omitempty"`
}

func (p IntakePlan) Publication() (PublicationScope, error) {
	scope := PublicationScope{Owner: p.Owner, Project: p.Project, RequestID: p.ID}
	var err error
	switch p.Action {
	case "upload":
		if p.Upload == nil || p.Copy != nil {
			return scope, invalidIntake()
		}
		scope.Fingerprint, err = p.Upload.Fingerprint()
		scope.ExpectedCount = 1
	case "copy":
		if p.Copy == nil || p.Upload != nil {
			return scope, invalidIntake()
		}
		canonical, copyErr := CanonicalCopy(p.Copy.IDs)
		if copyErr != nil {
			return scope, copyErr
		}
		if len(canonical.IDs) != len(p.Copy.IDs) {
			return scope, invalidIntake()
		}
		for index, id := range canonical.IDs {
			if p.Copy.IDs[index] != id {
				return scope, invalidIntake()
			}
		}
		scope.Fingerprint, err = canonical.Digest()
		scope.ExpectedCount = len(canonical.IDs)
	default:
		return scope, invalidIntake()
	}
	if err != nil {
		return scope, err
	}
	return scope, scope.Validate()
}
func (p IntakePlan) Bytes() ([]byte, error) {
	if _, err := p.Publication(); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}
func (p IntakePlan) Target() (string, error) {
	scope, err := p.Publication()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("/_internal/v1/video-project-assets/%s/writes/%s/%s/%s", p.Project, p.ID, p.Action, scope.Fingerprint), nil
}
func invalidIntake() error { return fault.New(422, "invalid_asset_intake", "素材摄取计划无效") }

var legacyTarget = regexp.MustCompile(`^/_internal/v1/video-project-assets/([A-Za-z0-9_-]{1,128})/writes/([a-f0-9]{32})/(upload|copy)/([a-f0-9]{64})$`)

func ExistingIntakeScope(owner, project, id, target string, count int) (PublicationScope, string, error) {
	match := legacyTarget.FindStringSubmatch(target)
	if match == nil || match[1] != project || match[2] != id {
		return PublicationScope{}, "", invalidIntake()
	}
	scope := PublicationScope{owner, project, id, match[4], count}
	if err := scope.Validate(); err != nil {
		return scope, "", err
	}
	if match[3] == "upload" && count != 1 {
		return scope, "", invalidIntake()
	}
	return scope, match[3], nil
}

// IntakeIssueUnknown protects an uncertain source COMMIT from being relabeled
// cancelled merely because the underlying database cause is context.Canceled.
type IntakeIssueUnknown struct{ Cause error }

func (*IntakeIssueUnknown) Error() string {
	return "素材摄取领取结果未确认，意图与原件保留供核对"
}
func (e *IntakeIssueUnknown) Unwrap() error { return e.Cause }
