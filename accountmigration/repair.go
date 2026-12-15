package accountmigration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/schema"
	"github.com/future-props-lab/video-editor/internal/storage"
)

// RepairTransferredMediaHistory is explicit stopped maintenance for a transfer
// made before media journals were archived. It never changes the original store.
func RepairTransferredMediaHistory(ctx context.Context, root, original string) error {
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	if err != nil {
		return err
	}
	prior, err := privatefile.Read(filepath.Join(original, "go-owner.json"), 4096)
	if err != nil || !bytes.Equal(current, prior) {
		return fmt.Errorf("original installation mismatch")
	}
	receipts, err := filepath.Glob(filepath.Join(root, "account-transfer-*.json"))
	if err != nil || len(receipts) != 1 {
		return fmt.Errorf("require one unambiguous transfer receipt")
	}
	raw, err := privatefile.Read(receipts[0], 1<<20)
	if err != nil {
		return err
	}
	var receipt struct{ Application, From, To string }
	if json.Unmarshal(raw, &receipt) != nil || receipt.Application != "dsh-video-editor" || receipt.From == "" || receipt.To == "" || receipt.From == receipt.To {
		return fmt.Errorf("invalid transfer receipt")
	}
	raw, err = privatefile.Read(filepath.Join(original, "core/embedded-workspace.json"), 1<<20)
	if err != nil {
		return err
	}
	var workspace struct{ Application struct{ AccountID string } }
	if json.Unmarshal(raw, &workspace) != nil || workspace.Application.AccountID != receipt.From {
		return fmt.Errorf("original account mismatch")
	}
	uri := url.URL{Scheme: "file", Path: filepath.Join(original, "video/service.db"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	// Schema and all proof validation are read-only on the original rollback.
	if err = sqlite.Check(ctx, db, "video", schema.Registries()["video"]); err != nil {
		return err
	}
	return storage.ArchiveAccountMediaHistory(ctx, db, root, receipt.From, receipt.To)
}
