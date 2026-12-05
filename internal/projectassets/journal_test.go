package projectassets

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestProjectAssetJournalCASRejectsDelayedAndUnknownEvidence(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	if err = os.MkdirAll(filepath.Join(root, "media", "journal"), 0700); err != nil {
		t.Fatal(err)
	}
	journal, err := OpenProjectAssetJournal(root, "media", "journal")
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	ctx := context.Background()
	first, err := journal.Put(ctx, "media-task", []byte(`{"private_nonce":"fixture"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = journal.Put(ctx, "media-task", []byte(`{"different":true}`), ""); err == nil {
		t.Fatal("existing journal adopted")
	}
	results := make(chan error, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			_, err := journal.Put(ctx, "media-task", []byte(`{"confirmed":true}`), first.SHA256)
			results <- err
		})
	}
	group.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatal("journal CAS had multiple winners", winners)
	}
	read, err := journal.Read(ctx, "media-task")
	if err != nil || string(read.Raw) != "{\"confirmed\":true}" {
		t.Fatal(read, err)
	}
	if err = journal.RemoveKnown(ctx, "media-task", first.SHA256); err == nil {
		t.Fatal("old callback removed new journal")
	}
	for range 2 {
		records, err := journal.Records(ctx)
		if err != nil || len(records) != 1 || records[0].SHA256 != read.SHA256 {
			t.Fatal(records, err)
		}
	}
	if _, err = journal.Put(ctx, "intake-new", []byte(`{"known":true}`), ""); err != nil {
		t.Fatal(err)
	}
	if records, err := journal.Records(ctx); err != nil || len(records) != 2 {
		t.Fatal("repeated enumeration missed new record", records, err)
	}
	if err = os.WriteFile(filepath.Join(root, "media", "journal", "unknown-version"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.Records(ctx); err == nil {
		t.Fatal("unknown journal was ignored")
	}
	if err = journal.RemoveKnown(ctx, "media-task", read.SHA256); err != nil {
		t.Fatal(err)
	}
}
func TestProjectAssetJournalDoesNotFollowReplacedRecord(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	os.MkdirAll(filepath.Join(root, "media", "journal"), 0700)
	journal, err := OpenProjectAssetJournal(root, "media", "journal")
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	outside := filepath.Join(root, "outside")
	if err = os.WriteFile(outside, []byte("do not read or remove"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root, "media", "journal", "media-task")); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.Read(context.Background(), "media-task"); err == nil {
		t.Fatal("journal followed a link")
	}
	if _, err = journal.Put(context.Background(), "media-task", []byte("new"), ""); err == nil {
		t.Fatal("journal replaced a link")
	}
	raw, err := os.ReadFile(outside)
	if err != nil || string(raw) != "do not read or remove" {
		t.Fatal(string(raw), err)
	}
}
