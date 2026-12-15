package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

// ArchiveAccountExportHistory runs only on a stopped private transfer stage.
// Old observations stay byte-exact, outside the active recovery journal. They
// cannot settle or authorize work for the new account.
func ArchiveAccountExportHistory(ctx context.Context, db *sql.DB, root, source, target string) error {
	rendering := filepath.Join(root, "rendering")
	journal, err := exporting.NewFileJournal(rendering)
	if err != nil {
		return err
	}
	defer journal.Close()
	store := &VideoExportStore{Projects: &Projects{db: db}}
	hashes := map[string]string{}
	err = journal.Walk(ctx, func(id string, raw []byte) error {
		var evidence exportEvidence
		if json.Unmarshal(raw, &evidence) != nil || evidence.Binding.Owner != source || evidence.Binding.Task != id {
			return fmt.Errorf("export history ownership mismatch")
		}
		var removed int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_go_export_removals_v1 WHERE task_id=?`, id).Scan(&removed); err != nil {
			return err
		}
		if removed > 0 {
			_, err := store.ReconcileExportObservation(ctx, raw, nil)
			if err != exporting.ErrExportRemoved {
				return fmt.Errorf("export history removal proof invalid: %w", err)
			}
		} else {
			h, _, err := store.readEvidence(ctx, raw)
			if err != nil {
				return err
			}
			if err = h.checkAttempt(ctx, db, "completed", "failed", "cancelled", "settled"); err != nil {
				return err
			}
			var status string
			if err = db.QueryRowContext(ctx, `SELECT status FROM video_editor_tasks WHERE id=? AND owner_user_id=?`, id, source).Scan(&status); err != nil {
				return err
			}
			if status != "completed" && status != "failed" && status != "cancelled" {
				return fmt.Errorf("unfinished export requires review before ownership transfer")
			}
		}
		hashes[id] = exportHash(raw)
		return nil
	})
	if err != nil {
		return err
	}
	if len(hashes) == 0 {
		return nil
	}
	if err = journal.Close(); err != nil {
		return err
	}
	archive := filepath.Join(rendering, ".go-video-export-history-"+exportHash([]byte(source + "/" + target))[:16])
	if _, err = os.Lstat(archive); !os.IsNotExist(err) {
		return fmt.Errorf("export archive destination already exists")
	}
	if err = os.Rename(filepath.Join(rendering, ".go-video-export-v1"), archive); err != nil {
		return err
	}
	manifest, _ := json.Marshal(struct {
		Source, Target string
		Receipts       map[string]string
	}{source, target, hashes})
	return privatefile.Write(filepath.Join(archive, "account-transfer.json"), manifest)
}
