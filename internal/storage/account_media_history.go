package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

// ArchiveAccountMediaHistory validates against the original provider store.
// Only journal records move; published artifact paths and bytes remain intact.
func ArchiveAccountMediaHistory(ctx context.Context, proof *sql.DB, root, source, target string) error {
	rendering := filepath.Join(root, "rendering")
	journal, err := projectassets.OpenProjectAssetJournal(rendering, "go-project-assets-v1", "journal")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer journal.Close()
	records, err := journal.Records(ctx)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	store := NewProjectAssetIntakes(&Projects{db: proof})
	media := func(plan projectassets.MediaPlan, nonce string) error {
		if plan.Owner != source || len(nonce) != 64 {
			return fmt.Errorf("historical media owner mismatch")
		}
		frozen, err := plan.Bytes()
		if err != nil {
			return err
		}
		h := &OwnedProjectMedia{store: store, plan: plan, nonce: nonce, frozen: frozen}
		if err = h.check(ctx, proof, "completed", "failed", "cancelled"); err != nil {
			return err
		}
		var status string
		if err = proof.QueryRowContext(ctx, `SELECT status FROM video_editor_tasks WHERE id=? AND owner_user_id=?`, plan.ID, source).Scan(&status); err != nil {
			return err
		}
		if status != "completed" && status != "failed" && status != "cancelled" {
			return fmt.Errorf("unfinished historical media")
		}
		return nil
	}
	intake := func(e intakeEvidence) error {
		if e.Plan.Owner != source {
			return fmt.Errorf("historical intake owner mismatch")
		}
		raw, _ := json.Marshal(e)
		h, _, err := store.readEvidence(ctx, raw)
		if err != nil {
			return err
		}
		return h.checkState(ctx, proof, "registered", "settled")
	}
	hashes := map[string]string{}
	for _, record := range records {
		switch strings.SplitN(record.Key, "-", 2)[0] {
		case "media":
			_, e, err := store.readMediaEvidence(record.Raw)
			if err != nil {
				return err
			}
			if err = media(e.Plan, e.Nonce); err != nil {
				return err
			}
		case "intake":
			var e intakeEvidence
			if json.Unmarshal(record.Raw, &e) != nil {
				return fmt.Errorf("invalid intake history")
			}
			if err = intake(e); err != nil {
				return err
			}
		case "registration":
			var e registrationEvidence
			if json.Unmarshal(record.Raw, &e) != nil {
				return fmt.Errorf("invalid registration history")
			}
			if err = intake(e.Intake); err != nil {
				return err
			}
			for _, m := range e.Media {
				if err = media(m.Plan, m.Nonce); err != nil {
					return err
				}
			}
		case "retry":
			var e retryEvidence
			if json.Unmarshal(record.Raw, &e) != nil || e.Version != 1 || e.Expected < 0 {
				return fmt.Errorf("invalid retry history")
			}
			if err = media(e.Plan, e.Nonce); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unconfirmed media custody requires review")
		}
		hashes[record.Key] = record.SHA256
	}
	if err = journal.Close(); err != nil {
		return err
	}
	parent := filepath.Join(rendering, "go-project-assets-v1")
	active := filepath.Join(parent, "journal")
	archive := filepath.Join(parent, "journal-history-"+exportHash([]byte(source + "/" + target))[:16])
	if _, err = os.Lstat(archive); !os.IsNotExist(err) {
		return fmt.Errorf("media archive already exists")
	}
	if err = os.Rename(active, archive); err != nil {
		return err
	}
	if err = os.Mkdir(active, 0700); err != nil {
		_ = os.Rename(archive, active)
		return err
	}
	raw, _ := json.Marshal(struct {
		Source, Target string
		Receipts       map[string]string
	}{source, target, hashes})
	return privatefile.Write(filepath.Join(archive, "account-transfer.json"), raw)
}
