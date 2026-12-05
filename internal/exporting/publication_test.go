package exporting

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/apphost/assets"
)

type fixtureLease struct {
	record          assets.Asset
	discard, commit int
}

func (f *fixtureLease) Close() error         { return nil }
func (f *fixtureLease) Record() assets.Asset { return f.record }
func (f *fixtureLease) DiscardKnownRollback(ctx context.Context) error {
	f.discard++
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("unbounded cleanup")
	}
	return nil
}
func (f *fixtureLease) Committed(context.Context) error { f.commit++; return nil }

type fixtureStager struct {
	lease *fixtureLease
	calls int
	after func()
}

func (f *fixtureStager) Prepare(context.Context, StageRequest, *os.File) (OriginalLease, error) {
	f.calls++
	if f.after != nil {
		f.after()
	}
	return f.lease, nil
}

type fixturePublication struct {
	prior *PublishedFile
	err   error
	calls int
}

func (f *fixturePublication) Prior(context.Context, StageRequest) (*PublishedFile, error) {
	return f.prior, nil
}
func (f *fixturePublication) Publish(_ context.Context, _ StageRequest, record assets.Asset) (PublishedFile, bool, error) {
	f.calls++
	if f.err != nil {
		return PublishedFile{}, false, f.err
	}
	return Published(record), true, nil
}
func publicationFixture(t *testing.T) (StageRequest, *os.File, *fixtureStager, *fixturePublication) {
	t.Helper()
	body := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'}
	path := filepath.Join(t.TempDir(), "movie.mp4")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	sum := sha256.Sum256(body)
	scope := StageRequest{Owner: "owner", Project: "project", RequestID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Filename: "movie.mp4", MIME: "video/mp4", SHA256: hex.EncodeToString(sum[:]), ByteSize: int64(len(body))}
	record := assets.Asset{ID: "asset", OwnerID: "owner", VideoProjectID: sql.NullString{String: "project", Valid: true}, OriginalFilename: "movie.mp4", DisplayName: "Movie", Kind: "video", MIMEType: "video/mp4", ByteSize: int64(len(body)), StorageVersion: 2, StorageKey: "owned-key", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	return scope, file, &fixtureStager{lease: &fixtureLease{record: record}}, &fixturePublication{}
}
func TestVideoPublisherKeepsUnknownButDiscardsOnlyProvenRollback(t *testing.T) {
	for _, mode := range []string{"success", "known-rollback", "unknown", "late-revoke", "wrong-record", "bad-storage-key"} {
		t.Run(mode, func(t *testing.T) {
			scope, file, stage, repository := publicationFixture(t)
			checks := 0
			fresh := func(context.Context) error {
				checks++
				if mode == "late-revoke" && checks == 2 {
					return context.Canceled
				}
				return nil
			}
			switch mode {
			case "known-rollback":
				repository.err = &PublicationRollback{Cause: errors.New("rolled back")}
			case "unknown":
				repository.err = errors.New("unknown commit")
			case "wrong-record":
				stage.lease.record.OwnerID = "foreign"
			case "bad-storage-key":
				stage.lease.record.StorageKey = "../foreign"
			}
			result, err := (Publisher{Stager: stage, Repository: repository}).Publish(context.Background(), scope, file, fresh)
			if mode == "success" {
				if err != nil || result.ID != "asset" || stage.lease.commit != 1 || stage.lease.discard != 0 {
					t.Fatal(result, stage.lease, err)
				}
				return
			}
			if err == nil {
				t.Fatal("failed publication acknowledged")
			}
			if mode == "unknown" {
				if stage.lease.discard != 0 || stage.lease.commit != 0 {
					t.Fatal("unknown original released")
				}
				return
			}
			if stage.lease.discard != 1 || stage.lease.commit != 0 {
				t.Fatal("proven rollback did not clean only its lease", stage.lease)
			}
		})
	}
}
func TestVideoPublisherChecksBytesOnReplayAndPreservesOriginalReceiptLabel(t *testing.T) {
	scope, file, stage, repository := publicationFixture(t)
	prior := Published(stage.lease.record)
	prior.OriginalFilename = "original-label.mp4"
	repository.prior = &prior
	result, err := (Publisher{Stager: stage, Repository: repository}).Publish(context.Background(), scope, file, func(context.Context) error { return nil })
	if err != nil || result.OriginalFilename != "original-label.mp4" || stage.calls != 0 || repository.calls != 0 {
		t.Fatal(result, err)
	}
	scope.SHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err = (Publisher{Stager: stage, Repository: repository}).Publish(context.Background(), scope, file, func(context.Context) error { return nil }); err == nil {
		t.Fatal("bad replay bytes received an accepted receipt")
	}
}
