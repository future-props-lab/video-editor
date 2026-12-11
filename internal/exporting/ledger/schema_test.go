package ledger_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/exporting/ledger"
	"github.com/future-props-lab/video-editor/internal/schema"
)

func TestAttemptLedgerRequiresExplicitUpgradeAndKeepsOriginalPrefix(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	prefix := []sqlite.Migration{}
	for _, migration := range schema.Registries()["video"] {
		if migration.ID == ledger.Version {
			break
		}
		prefix = append(prefix, migration)
	}
	if err = sqlite.Apply(ctx, db, "video", prefix); err != nil {
		t.Fatal(err)
	}
	current := append(append([]sqlite.Migration{}, prefix...), ledger.Migrations()...)
	if err = sqlite.Check(ctx, db, "video", current); err == nil {
		t.Fatal("normal open silently accepted a missing attempt ledger")
	}
	if err = sqlite.Apply(ctx, db, "video", current); err != nil {
		t.Fatal("explicit upgrade failed", err)
	}
	if err = sqlite.Check(ctx, db, "video", current); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT position,version,checksum FROM _fpl_service_schema ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var position int
		var version, checksum string
		if err := rows.Scan(&position, &version, &checksum); err != nil {
			t.Fatal(err)
		}
		if position != count || version != current[count].ID || checksum != current[count].Checksum() {
			t.Fatal("original migration prefix changed", position, version)
		}
		count++
	}
	if err = rows.Err(); err != nil || count != len(current) {
		t.Fatal(count, err)
	}
}
