package ledger_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets/ledger"
	"github.com/future-props-lab/video-editor/internal/schema"
)

func TestProjectAssetLedgerRequiresExplicitAppendAndPreservesExistingPrefix(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "video.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	baseline := []sqlite.Migration{}
	for _, migration := range schema.Registries()["video"] {
		if migration.ID != ledger.Version {
			baseline = append(baseline, migration)
		}
	}
	if err = sqlite.Apply(ctx, db, "video", baseline); err != nil {
		t.Fatal(err)
	}
	complete := append(append([]sqlite.Migration{}, baseline...), ledger.Migrations()...)
	if err = sqlite.Check(ctx, db, "video", complete); err == nil {
		t.Fatal("normal check accepted missing native component")
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='video_go_asset_intakes_v1'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("read/check silently initialized state", count, err)
	}
	if err = sqlite.Apply(ctx, db, "video", complete); err != nil {
		t.Fatal(err)
	}
	if err = sqlite.Check(ctx, db, "video", complete); err != nil {
		t.Fatal(err)
	}
	for _, migration := range baseline {
		var checksum string
		if err = db.QueryRow(`SELECT checksum FROM _fpl_service_schema WHERE service='video' AND version=?`, migration.ID).Scan(&checksum); err != nil || checksum != migration.Checksum() {
			t.Fatal("historical prefix changed", migration.ID, err)
		}
	}
	if _, err = db.Exec(`INSERT INTO video_go_asset_intakes_v1(intake_id,nonce_sha256,binding_sha256,operation,phase,frozen,created_at,updated_at) VALUES('missing-source','n','b','upload','reserved','{}','t','t')`); err == nil {
		t.Fatal("private intake exists without original source intent")
	}
}
