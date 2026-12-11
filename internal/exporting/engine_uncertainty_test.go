package exporting

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPartialTransferFailureRetainsOnlyObservedOriginal(t *testing.T) {
	engine, destination := exportFixture(t)
	body := []byte("synthetic observed partial MP4 original")
	script := filepath.Join(t.TempDir(), "partial_engine.py")
	program := "import sys,time\nfrom pathlib import Path\nsys.stdin.buffer.read()\nPath('output.mp4').write_bytes(bytes.fromhex('" + hex.EncodeToString(body) + "'))\ntime.sleep(30)\n"
	if err := os.WriteFile(script, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	engine.config.Script = script
	readonly, err := os.Open(destination.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer readonly.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err = engine.Render(ctx, "owner", "project", Request{Document: colorDocument(t, 100000), Preset: "720p30", EndUS: 100000, Filename: "partial.mp4", Files: []Input{}}, readonly)
	if !engineUnconfirmed(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("transfer failure lost uncertainty/cancellation", err)
	}
	entries, err := os.ReadDir(engine.config.Staging)
	if err != nil || len(entries) != 1 {
		t.Fatal("only observed workspace deleted", entries, err)
	}
	kept, err := os.ReadFile(filepath.Join(engine.config.Staging, entries[0].Name(), "output.mp4"))
	if err != nil || string(kept) != string(body) {
		t.Fatal("only original changed", err)
	}
}

func TestCleanupUncertaintyTakesPrecedenceOverCancellation(t *testing.T) {
	for _, err := range []error{PreserveEngineUncertainty(context.Canceled), errors.Join(context.Canceled, process.ErrDuplexCleanup)} {
		if !engineUnconfirmed(err) {
			t.Fatal("cleanup failure looked like confirmed cancellation", err)
		}
	}
	if engineUnconfirmed(context.Canceled) {
		t.Fatal("ordinary reclaimed cancellation incorrectly unknown")
	}
}
