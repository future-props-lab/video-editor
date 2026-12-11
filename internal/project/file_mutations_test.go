package project

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"os"
	"reflect"
	"testing"
)

func TestVideoFileMutationSourceDTOAndDigest(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-file-mutations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Python, Pydantic string
		Cases            []struct {
			Name   string
			Input  json.RawMessage
			Valid  bool
			Digest string
			Scope  json.RawMessage
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || fixture.Python != "3.13.15" || fixture.Pydantic != "2.14.4" || len(fixture.Cases) != 81 {
		t.Fatal("invalid Source vectors")
	}
	policy := ReferencePolicy{}
	for _, v := range fixture.Cases {
		t.Run(v.Name, func(t *testing.T) {
			change, err := policy.Parse(v.Input)
			if err == nil {
				change, err = policy.Canonical(change)
			}
			if !v.Valid {
				if err == nil {
					t.Fatal("accepted invalid command")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			digest, err := change.Digest()
			if err != nil || digest != v.Digest {
				t.Fatal(digest, v.Digest, err)
			}
			for _, scope := range change.ProviderFields {
				var got, want any
				json.Unmarshal(scope, &got)
				json.Unmarshal(v.Scope, &want)
				if !reflect.DeepEqual(got, want) {
					t.Fatal(string(scope), string(v.Scope))
				}
			}
		})
	}
}

type filePolicyFacts struct {
	projection    assets.FileProjection
	projectionErr error
	receipt       assets.FileWriteReceipt
	receiptErr    error
	request       string
}

func (f *filePolicyFacts) Projection(context.Context, string, string) (assets.FileProjection, error) {
	return f.projection, f.projectionErr
}
func (f *filePolicyFacts) WriteReceipt(_ context.Context, scope assets.ProjectScope, request string) (assets.FileWriteReceipt, error) {
	f.request = request
	return f.receipt, f.receiptErr
}
func TestVideoFileMutationUsesProjectProjectionAndOriginalReceiptNotAssetRevision(t *testing.T) {
	ctx := context.Background()
	policy := ReferencePolicy{}
	name := "名称"
	change, err := FileMutationChange("request", "asset", 7, FileMutation{Project: "project", DisplayName: &name})
	if err != nil {
		t.Fatal(err)
	}
	original := assets.Asset{ID: "asset", OwnerID: "owner", Revision: 0, StorageVersion: 2, VideoProjectID: sql.NullString{String: "project", Valid: true}}
	facts := &filePolicyFacts{projection: assets.FileProjection{ResourceRevision: 3}}
	if err = policy.ValidateFileMutation(ctx, facts, change, original); err != nil {
		t.Fatal("metadata revision must not equal original revision", err)
	}
	for _, mode := range []string{"missing", "deleted", "pending", "foreign", "mixed"} {
		f := *facts
		a := original
		switch mode {
		case "missing":
			f.projectionErr = sql.ErrNoRows
		case "deleted":
			f.projection.Deleted = true
		case "pending":
			f.projection.PendingExisting = 1
		case "foreign":
			a.VideoProjectID.String = "other"
		case "mixed":
			a.ProjectID = sql.NullString{String: "visual", Valid: true}
		}
		if policy.ValidateFileMutation(ctx, &f, change, a) == nil {
			t.Fatal(mode)
		}
	}
	render := "00000000-0000-4000-8000-000000000000"
	change, err = FileMutationChange("remove", "asset", 7, FileMutation{Project: "project", RenderID: &render})
	if err != nil {
		t.Fatal(err)
	}
	facts.receipt = assets.FileWriteReceipt{ProjectID: "project", Result: json.RawMessage(`[{"id":"asset"}]`)}
	if err = policy.ValidateFileMutation(ctx, facts, change, original); err != nil || facts.request != "00000000000040008000000000000000" {
		t.Fatal(facts.request, err)
	}
	for _, raw := range []string{`[]`, `[{"id":"other"}]`, `[{"id":"asset"},{"id":"other"}]`} {
		facts.receipt.Result = json.RawMessage(raw)
		if policy.ValidateFileMutation(ctx, facts, change, original) == nil {
			t.Fatal(raw)
		}
	}
	facts.receiptErr = sql.ErrNoRows
	if err = policy.ValidateFileMutation(ctx, facts, change, original); err != nil {
		t.Fatal("historical export without a publication receipt cannot be removed", err)
	}
}
