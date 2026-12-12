// Package schema owns this application's frozen historical service schemas.
package schema

import (
	"context"
	"database/sql"
	_ "embed"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/workshopschema"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting/ledger"
	projectassetledger "github.com/future-props-lab/video-editor/internal/projectassets/ledger"
)

//go:embed legacy.json
var legacy []byte

// Registries returns independent values, preventing callers from changing startup checks.
func Registries() map[string][]sqlite.Migration {
	result := workshopschema.MustRegistries(legacy)
	result["video"] = append(result["video"], operations.Migrations()...)
	result["video"] = append(result["video"], ledger.Migrations()...)
	result["video"] = append(result["video"], projectassetledger.Migrations()...)
	result["video"] = append(result["video"], ledger.RemovalMigrations()...)
	result["video"] = append(result["video"], ledger.SnapshotMigrations()...)
	result["video"] = append(result["video"], ledger.ProjectRemovalMigrations()...)
	result["video"] = append(result["video"], ledger.SegmentHandoffMigrations()...)
	return result
}

func Open(ctx context.Context, root, service string) (*sql.DB, error) {
	return workshopschema.Open(ctx, root, service, Registries())
}

// Initialize is reserved for an explicit CLI operation in a new staging directory.
func Initialize(ctx context.Context, root string) error {
	return workshopschema.Initialize(ctx, root, Registries())
}
