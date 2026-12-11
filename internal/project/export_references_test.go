package project

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func TestVideoExportPinUsesBaseEnvelopeAndTrustedProjectPreparationScope(t *testing.T) {
	scopes := NewExportReferenceScopes()
	policy := ReferencePolicy{Exports: scopes}
	change := assets.ReferenceChange{RequestID: "retain-export", Kind: "export", ResourceID: "task", Expected: -1, Assets: []string{"file"}}
	release, err := scopes.Bind("owner", "project", change, map[string]string{"file": strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := policy.Canonical(change)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := canonical.Digest()
	if err != nil || digest != "4819eb97b7e30c1c1fd7027d8cffce5ea61ed13c947cf80c4bfd4a976e5b9a1e" {
		t.Fatal("original base export digest changed", digest, err)
	}
	raw, _ := json.Marshal(canonical)
	if strings.Contains(string(raw), "project_id") || strings.Contains(string(raw), "metadata_asset_ids") || strings.Contains(string(raw), "carried_asset_ids") {
		t.Fatal("new envelope invented", string(raw))
	}
	asset := assets.Asset{ID: "file", OwnerID: "owner", VideoProjectID: sql.NullString{String: "project", Valid: true}}
	if err = policy.ValidateAsset(canonical, asset); err != nil {
		t.Fatal(err)
	}
	foreign := asset
	foreign.VideoProjectID.String = "other"
	if err = policy.ValidateAsset(canonical, foreign); err == nil {
		t.Fatal("other project pinned")
	}
	foreign = asset
	foreign.OwnerID = "other"
	if err = policy.ValidateAsset(canonical, foreign); err == nil {
		t.Fatal("other owner pinned")
	}
	changed := change
	changed.RequestID = "different-request"
	if _, err = policy.Canonical(changed); err == nil {
		t.Fatal("binding accepted a different prepared change")
	}
	release()
	release()
	if err = policy.ValidateAsset(change, asset); err == nil {
		t.Fatal("closed preparation scope still grants a fresh pin")
	}
	if _, err = policy.Canonical(change); err != nil {
		t.Fatal("closed scope invalidated an already accepted receipt", err)
	}
	if _, err = scopes.Bind("owner", "project", change, map[string]string{}); err == nil {
		t.Fatal("partial frozen file closure accepted")
	}
}
