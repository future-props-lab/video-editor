package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func prepareProjectCandidate(t *testing.T, files *assets.Store, project, request, name string, fill color.NRGBA) (projectassets.Candidate, *assets.PreparedOriginal) {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			canvas.SetNRGBA(x, y, fill)
		}
	}
	var body bytes.Buffer
	if err := png.Encode(&body, canvas); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(path, body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	sum := sha256.Sum256(body.Bytes())
	descriptor := contracts.OriginalDescription{Filename: name, MIMEType: "image/png", ByteSize: int64(body.Len()), ContentSHA256: hex.EncodeToString(sum[:])}
	lease, err := files.PrepareOriginal(context.Background(), assets.OriginalRequest{Owner: "owner", RequestID: request, Filename: name, MIME: descriptor.MIMEType, SHA256: descriptor.ContentSHA256, ByteSize: descriptor.ByteSize, MaxBytes: 200 << 20, Placement: assets.Asset{VideoProjectID: sql.NullString{String: project, Valid: true}}}, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lease.Close() })
	return projectassets.Candidate{Record: lease.Record(), Description: descriptor}, lease
}
func TestProjectAssetPublicationCommitsBatchAndOriginalSourceReceipt(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	project, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	repo, err := NewProjectAssetPublication(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	files := s.originals.(*assets.Store)
	a, la := prepareProjectCandidate(t, files, project.ID, strings.Repeat("a", 32), "中文.png", color.NRGBA{R: 18, G: 52, B: 86, A: 255})
	b, lb := prepareProjectCandidate(t, files, project.ID, strings.Repeat("a", 32), "second.png", color.NRGBA{R: 7, G: 8, B: 9, A: 255})
	query, err := projectassets.CanonicalCopy([]string{"source-b", "source-a"})
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := query.Digest()
	if err != nil {
		t.Fatal(err)
	}
	scope := projectassets.PublicationScope{Owner: "owner", Project: project.ID, RequestID: strings.Repeat("a", 32), Fingerprint: fingerprint, ExpectedCount: 2}
	originals, created, err := repo.Publish(ctx, scope, []projectassets.Candidate{a, b})
	if err != nil || !created || len(originals) != 2 {
		t.Fatal(originals, created, err)
	}
	for _, lease := range []*assets.PreparedOriginal{la, lb} {
		if err = lease.Committed(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for index, candidate := range []projectassets.Candidate{a, b} {
		if originals[index].ID != candidate.Record.ID || originals[index].OriginalFilename != candidate.Description.Filename {
			t.Fatal(originals)
		}
		file, record, err := files.Content(ctx, "owner", candidate.Record.ID)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.New()
		count, copyErr := io.Copy(hash, file)
		file.Close()
		if copyErr != nil || count != record.ByteSize || hex.EncodeToString(hash.Sum(nil)) != candidate.Description.ContentSHA256 {
			t.Fatal("actual owned original differs", record, copyErr)
		}
	}
	var rawFingerprint string
	if err = filesDB.QueryRow(`SELECT fingerprint FROM asset_video_file_write_receipts WHERE owner_user_id='owner' AND request_id=?`, scope.RequestID).Scan(&rawFingerprint); err != nil || rawFingerprint != fingerprint {
		t.Fatal(rawFingerprint, err)
	}
	again, created, err := repo.Publish(ctx, scope, []projectassets.Candidate{a, b})
	if err != nil || created || again[0].ID != originals[0].ID {
		t.Fatal("batch replay republished", again, created, err)
	}
	scope.ExpectedCount = 1
	if _, err = repo.Prior(ctx, scope); err == nil {
		t.Fatal("wrong receipt count accepted")
	}
	scope.ExpectedCount = 2
	scope.Owner = "other"
	if prior, err := repo.Prior(ctx, scope); err != nil || prior != nil {
		t.Fatal("foreign read", prior, err)
	}
}
func TestProjectAssetPublicationRejectsHalfWritesAndRetainsAmbiguousCommit(t *testing.T) {
	for _, mode := range []string{"ignore-second", "ignore-receipt", "unknown-commit", "deletion-fence", "legacy-pending", "missing-set"} {
		t.Run(mode, func(t *testing.T) {
			s, filesDB, _ := videoExportFixtureWithAssets(t)
			project, _ := exportProject(t, s.Projects)
			ctx := context.Background()
			repo, err := NewProjectAssetPublication(ctx, filesDB)
			if err != nil {
				t.Fatal(err)
			}
			files := s.originals.(*assets.Store)
			a, la := prepareProjectCandidate(t, files, project.ID, strings.Repeat("b", 32), "first.png", color.NRGBA{R: 1, A: 255})
			b, lb := prepareProjectCandidate(t, files, project.ID, strings.Repeat("b", 32), "second.png", color.NRGBA{G: 2, A: 255})
			scope := projectassets.PublicationScope{Owner: "owner", Project: project.ID, RequestID: strings.Repeat("b", 32), Fingerprint: strings.Repeat("c", 64), ExpectedCount: 2}
			switch mode {
			case "ignore-second":
				_, err = filesDB.Exec(`CREATE TRIGGER ignore_second BEFORE INSERT ON visual_assets WHEN NEW.original_filename='second.png' BEGIN SELECT RAISE(IGNORE); END`)
			case "ignore-receipt":
				_, err = filesDB.Exec(`CREATE TRIGGER ignore_receipt BEFORE INSERT ON asset_video_file_write_receipts BEGIN SELECT RAISE(IGNORE); END`)
			case "unknown-commit":
				_, err = filesDB.Exec(`CREATE TABLE synthetic_parent(id TEXT PRIMARY KEY);CREATE TABLE synthetic_child(id TEXT REFERENCES synthetic_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER ambiguous_batch AFTER INSERT ON asset_video_file_write_receipts BEGIN INSERT INTO synthetic_child(id) VALUES('missing'); END`)
			case "legacy-pending":
				_, err = filesDB.Exec(`INSERT INTO asset_reference_intents(id,owner_user_id,service_id,request_id,reference_set_id,
 expected_resource_revision,payload_sha256,state,prepared_result,created_at,updated_at)
 SELECT 'pending','owner','legacy','update',id,0,'digest','prepared','{}',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP
 FROM asset_reference_sets WHERE owner_user_id='owner' AND service_id='video' AND resource_kind='project' AND resource_id=?`, project.ID)
			case "missing-set":
				_, err = filesDB.Exec(`UPDATE asset_reference_sets SET owner_user_id='other' WHERE service_id='video' AND resource_kind='project' AND resource_id=?`, project.ID)
			case "deletion-fence":
				_, err = filesDB.Exec(`UPDATE asset_reference_sets SET deleted=1 WHERE service_id='video' AND resource_kind='project' AND resource_id=?`, project.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, created, err := repo.Publish(ctx, scope, []projectassets.Candidate{a, b})
			if err == nil || created {
				t.Fatal("unconfirmed batch acknowledged", created, err)
			}
			if code := map[string]string{"legacy-pending": "video_project_deletion_pending", "missing-set": "video_project_unverified", "deletion-fence": "not_found"}[mode]; code != "" {
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Code != code {
					t.Fatalf("expected %s, got %v", code, err)
				}
			}
			var rollback *projectassets.PublicationRollback
			var commit *sqlite.CommitError
			if mode == "unknown-commit" {
				if errors.As(err, &rollback) || !errors.As(err, &commit) {
					t.Fatal("unknown COMMIT guessed rollback", err)
				}
				return
			}
			if !errors.As(err, &rollback) {
				t.Fatal("known rollback not classified", err)
			}
			var count, receipts int
			if err = filesDB.QueryRow(`SELECT count(*) FROM visual_assets`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if err = filesDB.QueryRow(`SELECT count(*) FROM asset_video_file_write_receipts`).Scan(&receipts); err != nil || count != 0 || receipts != 0 {
				t.Fatal("half publication survived", count, receipts, err)
			}
			if err = la.DiscardKnownRollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err = lb.DiscardKnownRollback(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestProjectAssetPublicationConcurrentBatchHasOneIdentityAndLosersDiscardOwnLeases(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	project, _ := exportProject(t, s.Projects)
	ctx := context.Background()
	repo, err := NewProjectAssetPublication(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	files := s.originals.(*assets.Store)
	scope := projectassets.PublicationScope{Owner: "owner", Project: project.ID, RequestID: strings.Repeat("d", 32), Fingerprint: strings.Repeat("e", 64), ExpectedCount: 1}
	candidates := make([]projectassets.Candidate, 8)
	leases := make([]*assets.PreparedOriginal, 8)
	for index := range 8 {
		candidates[index], leases[index] = prepareProjectCandidate(t, files, project.ID, scope.RequestID, "movie.png", color.NRGBA{R: 9, A: 255})
	}
	var group sync.WaitGroup
	ids := make(chan string, 8)
	wins := make(chan bool, 8)
	for index := range 8 {
		group.Go(func() {
			items, created, err := repo.Publish(ctx, scope, []projectassets.Candidate{candidates[index]})
			if err != nil {
				t.Error(err)
				return
			}
			if created {
				err = leases[index].Committed(ctx)
			} else {
				err = leases[index].DiscardKnownRollback(ctx)
			}
			if err != nil {
				t.Error(err)
				return
			}
			ids <- items[0].ID
			wins <- created
		})
	}
	group.Wait()
	close(ids)
	close(wins)
	identity := ""
	for id := range ids {
		if identity == "" {
			identity = id
		}
		if id != identity {
			t.Fatal("same request acquired multiple asset identities")
		}
	}
	count := 0
	for won := range wins {
		if won {
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	file, _, err := files.Content(ctx, "owner", identity)
	if err != nil {
		t.Fatal("loser removed winner original", err)
	}
	file.Close()
}
