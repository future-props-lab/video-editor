package exporting

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func journalProof(t *testing.T, id, nonce string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"version": 1, "binding": map[string]string{"Task": id}, "nonce": nonce, "observation": map[string]string{"phase": "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestExportJournalRejectsIdentityChangesLinksAndUnknownCleanup(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	journal, err := NewFileJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	ctx := context.Background()
	id := uuid.NewString()
	proof := journalProof(t, id, strings.Repeat("a", 64))
	if err = journal.Save(ctx, id, proof); err != nil {
		t.Fatal(err)
	}
	if err = journal.Save(ctx, id, journalProof(t, id, strings.Repeat("b", 64))); err == nil {
		t.Fatal("changed private owner proof accepted")
	}
	if err = journal.Save(ctx, uuid.NewString(), proof); err == nil {
		t.Fatal("mismatched task path accepted")
	}
	file, err := journal.OpenOutput(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("unknown"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err = journal.ConfirmCompleted(ctx, id, Output{ByteSize: 7, SHA256: strings.Repeat("a", 64), Partial: true}); err == nil {
		t.Fatal("partial output cleaned")
	}
	path := filepath.Join(root, ".go-video-export-v1", id+".mp4")
	if body, err := os.ReadFile(path); err != nil || string(body) != "unknown" {
		t.Fatal(string(body), err)
	}
	linkedID := uuid.NewString()
	if err = os.Symlink(path, filepath.Join(root, ".go-video-export-v1", linkedID+".json")); err != nil {
		t.Fatal(err)
	}
	if err = journal.Walk(ctx, func(string, []byte) error { return nil }); err == nil {
		t.Fatal("linked recovery evidence followed")
	}
	if err = os.Remove(filepath.Join(root, ".go-video-export-v1", linkedID+".json")); err != nil {
		t.Fatal(err)
	}
	if err = journal.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewFileJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	count := 0
	if err = restarted.Walk(ctx, func(got string, raw []byte) error {
		count++
		if got != id || string(raw) != string(proof) {
			t.Fatal(got)
		}
		return nil
	}); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	fd, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()
	if _, err = io.ReadAll(fd); err != nil {
		t.Fatal(err)
	}
}
