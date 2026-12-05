package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestActualMediaArtifactsRetainVerifiedResultAcrossEngineCleanupAndReopen(t *testing.T) {
	engine, root, staging := mediaEngineFixture(t)
	input := mediaOriginal(t, filepath.Join(root, "source.png"), "image", "image/png")
	descriptor := mediaDescriptor(t, input, "image", "image/png")
	plan := MediaPlan{ID: "media-task", Owner: "owner", Project: "project", IntakeID: "0123456789abcdef0123456789abcdef", Descriptor: descriptor}
	outputs := mediaDestinations(t, root)
	result, err := engine.Process(context.Background(), descriptor, input, outputs)
	if err != nil {
		t.Fatal(err)
	}
	if names, err := os.ReadDir(staging); err != nil || len(names) != 0 {
		t.Fatal("engine workspace survived successful transfer", names, err)
	}
	if err = os.Mkdir(filepath.Join(root, "artifacts"), 0700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenMediaArtifacts(root, "artifacts")
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := store.Preserve(context.Background(), plan, result, outputs)
	if err != nil {
		t.Fatal(err)
	}
	observation := MediaObservation{Status: "completed", Result: result, Artifact: artifact}
	if err = store.Verify(context.Background(), plan, observation); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, output := range outputs {
		if err = output.Truncate(0); err != nil {
			t.Fatal(err)
		}
	}
	store, err = OpenMediaArtifacts(root, "artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	file, err := store.Open(context.Background(), plan, result, *artifact, "thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(hash, file)
	if err != nil || count != result.Variants["thumbnail"].ByteSize || hex.EncodeToString(hash.Sum(nil)) != result.Variants["thumbnail"].SHA256 {
		t.Fatal(count, err)
	}
	foreign := plan
	foreign.Owner = "other"
	if _, err = store.Open(context.Background(), foreign, result, *artifact, "thumbnail"); err == nil {
		t.Fatal("foreign plan read private media")
	}
	// Same-size edits and an unchanged display descriptor cannot replace custody.
	path := filepath.Join(root, "artifacts", artifact.Key, "thumbnail")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.Verify(context.Background(), plan, observation); err == nil {
		t.Fatal("changed media bytes accepted")
	}
}

func TestMediaArtifactUnknownAndPartialCannotBecomeReady(t *testing.T) {
	plan := MediaPlan{ID: "task", Owner: "owner", Project: "project", Descriptor: MediaDescriptor{AssetID: "asset", Filename: "source.png", MIME: "image/png", Kind: "image", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", ByteSize: 2}}
	observation := MediaObservation{Status: "completed", Result: MediaResult{ExecutionUnconfirmed: true, Probe: []byte(`{"streams":[{"codec_type":"video","width":1,"height":1}]}`), Fingerprint: plan.Descriptor.SHA256}, Artifact: &MediaArtifact{Key: "media-0123456789abcdef0123456789abcdef", SHA256: plan.Descriptor.SHA256}}
	if err := observation.Validate(plan); err == nil {
		t.Fatal("unknown engine became ready")
	}
}
