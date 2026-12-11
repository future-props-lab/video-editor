package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/exporting"
)

func publicationRecord(project, id string) assets.Asset {
	return assets.Asset{ID: id, OwnerID: "owner", VideoProjectID: sql.NullString{String: project, Valid: true}, OriginalFilename: "movie.mp4", DisplayName: "Movie", Kind: "video", MIMEType: "video/mp4", ByteSize: 24, StorageKey: "key-" + id, StorageVersion: 2, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
}
func TestVideoPublicationUsesOriginalOwnedReceiptAndOneAtomicWinner(t *testing.T) {
	s, db, _ := videoExportFixtureWithAssets(t)
	p, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	repository, err := NewVideoPublicationRepository(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	scope := exporting.StageRequest{Owner: "owner", Project: p.ID, RequestID: strings.Repeat("a", 32), Filename: "movie.mp4", MIME: "video/mp4", SHA256: strings.Repeat("b", 64), ByteSize: 24}
	var group sync.WaitGroup
	results := make(chan string, 8)
	created := make(chan bool, 8)
	for index := range 8 {
		group.Go(func() {
			record := publicationRecord(p.ID, string(rune('a'+index)))
			result, new, err := repository.Publish(ctx, scope, record)
			if err != nil {
				t.Error(err)
				return
			}
			results <- result.ID
			created <- new
		})
	}
	group.Wait()
	close(results)
	close(created)
	identity := ""
	for id := range results {
		if identity == "" {
			identity = id
		}
		if id != identity {
			t.Fatal("publication replay returned a new identity", id, identity)
		}
	}
	count := 0
	for value := range created {
		if value {
			count++
		}
	}
	if count != 1 {
		t.Fatal("multiple publication winners", count)
	}
	var assetsCount, receipts int
	db.QueryRow(`SELECT count(*) FROM visual_assets`).Scan(&assetsCount)
	db.QueryRow(`SELECT count(*) FROM asset_video_file_write_receipts`).Scan(&receipts)
	if assetsCount != 1 || receipts != 1 {
		t.Fatal("split asset/receipt commit", assetsCount, receipts)
	}
	previous, err := repository.Prior(ctx, scope)
	if err != nil || previous == nil || previous.ID != identity {
		t.Fatal(previous, err)
	}
	foreign := scope
	foreign.Project = "another"
	if _, err = repository.Prior(ctx, foreign); err == nil {
		t.Fatal("same request moved to another project")
	}
	foreign = scope
	foreign.Owner = "other"
	if result, err := repository.Prior(ctx, foreign); err != nil || result != nil {
		t.Fatal("other owner read publication", result, err)
	}
	// Deleting the original does not erase the acceptance receipt or resurrect
	// its bytes/identity on replay. A project consumer must check actual content.
	if _, err = db.Exec(`DELETE FROM visual_assets WHERE id=?`, identity); err != nil {
		t.Fatal(err)
	}
	result, new, err := repository.Publish(ctx, scope, publicationRecord(p.ID, "new-candidate"))
	if err != nil || new || result.ID != identity {
		t.Fatal("receipt replay resurrected a deleted original", result, err)
	}
	db.QueryRow(`SELECT count(*) FROM visual_assets`).Scan(&assetsCount)
	if assetsCount != 0 {
		t.Fatal("deleted accepted original recreated")
	}
}
func TestVideoPublicationIgnoresNoSQLWriteAndPreservesProjectFence(t *testing.T) {
	for _, mode := range []string{"ignore-asset", "ignore-receipt", "deletion-fence", "foreign-record"} {
		t.Run(mode, func(t *testing.T) {
			s, db, _ := videoExportFixtureWithAssets(t)
			p, _ := exportProject(t, s.Projects)
			ctx := context.Background()
			repository, err := NewVideoPublicationRepository(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			scope := exporting.StageRequest{Owner: "owner", Project: p.ID, RequestID: strings.Repeat("c", 32), Filename: "movie.mp4", MIME: "video/mp4", SHA256: strings.Repeat("d", 64), ByteSize: 24}
			record := publicationRecord(p.ID, "new")
			switch mode {
			case "ignore-asset":
				_, err = db.Exec(`CREATE TRIGGER ignore_publication BEFORE INSERT ON visual_assets BEGIN SELECT RAISE(IGNORE); END`)
			case "ignore-receipt":
				_, err = db.Exec(`CREATE TRIGGER ignore_publication BEFORE INSERT ON asset_video_file_write_receipts BEGIN SELECT RAISE(IGNORE); END`)
			case "deletion-fence":
				_, err = s.References.Prepare(ctx, "owner", assets.ReferenceChange{RequestID: "prepare-delete", Kind: "project", ResourceID: p.ID, Expected: 0, Assets: []string{}})
			case "foreign-record":
				record.VideoProjectID.String = "foreign"
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, created, err := repository.Publish(ctx, scope, record); err == nil || created {
				t.Fatal("bad publication acknowledged", err)
			} else {
				var rollback *exporting.PublicationRollback
				if !errors.As(err, &rollback) {
					t.Fatal("known rollback lost explicit fact", err)
				}
			}
			var assetsCount, receiptCount int
			db.QueryRow(`SELECT count(*) FROM visual_assets`).Scan(&assetsCount)
			db.QueryRow(`SELECT count(*) FROM asset_video_file_write_receipts`).Scan(&receiptCount)
			if assetsCount != 0 || receiptCount != 0 {
				t.Fatal("failed publication partially committed", assetsCount, receiptCount)
			}
		})
	}
}

func TestVideoPublicationCommitFailureRemainsUnconfirmedInsteadOfRollbackFact(t *testing.T) {
	s, db, _ := videoExportFixtureWithAssets(t)
	p, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	repository, err := NewVideoPublicationRepository(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE hold_publication_commit(id TEXT REFERENCES visual_assets(id) DEFERRABLE INITIALLY DEFERRED); CREATE TRIGGER hold_publication_commit BEFORE INSERT ON asset_video_file_write_receipts BEGIN INSERT INTO hold_publication_commit VALUES('missing-parent'); END`)
	if err != nil {
		t.Fatal(err)
	}
	scope := exporting.StageRequest{Owner: "owner", Project: p.ID, RequestID: strings.Repeat("e", 32), Filename: "movie.mp4", MIME: "video/mp4", SHA256: strings.Repeat("f", 64), ByteSize: 24}
	_, created, err := repository.Publish(ctx, scope, publicationRecord(p.ID, "new"))
	if err == nil || created {
		t.Fatal("deferred COMMIT failure acknowledged", err)
	}
	var rollback *exporting.PublicationRollback
	if errors.As(err, &rollback) {
		t.Fatal("unconfirmed commit turned into unlink authority", err)
	}
	// Synthetic fault cleanup only: the application never executes this command
	// to guess an uncertain publication's outcome or erase its retained original.
	db.Exec(`ROLLBACK`)
}
