package projectassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestPreservedSourceMediaRetainsBytesAndRejectsScopeDriftAndCorruption(t *testing.T) {
	ctx := context.Background()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	snapshot := filepath.Join(base, "snapshot")
	target := filepath.Join(base, "target")
	relative := "rendering/accounts/owner/video-media"
	fileRelative := "job/outputs/original-thumbnail.png"
	if e = os.MkdirAll(filepath.Join(snapshot, relative, filepath.Dir(fileRelative)), 0700); e != nil {
		t.Fatal(e)
	}
	os.Mkdir(target, 0700)
	var body bytes.Buffer
	png.Encode(&body, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	raw := body.Bytes()
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	sourcePath := filepath.Join(snapshot, relative, fileRelative)
	os.WriteFile(sourcePath, raw, 0400)
	manifestRaw, _ := json.Marshal(sourcebusiness.Manifest{Files: map[string]sourcebusiness.ManifestEntry{relative + "/" + fileRelative: {Bytes: int64(len(raw)), SHA256: hash, Mode: 0400}}, Symlinks: map[string]string{}})
	manifest := filepath.Join(base, "manifest.json")
	os.WriteFile(manifest, manifestRaw, 0600)
	sum = sha256.Sum256(manifestRaw)
	manifestSHA := hex.EncodeToString(sum[:])
	revision := strings.Repeat("a", 40)
	filepath.WalkDir(snapshot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0500)
		}
		return nil
	})
	t.Cleanup(func() {
		filepath.WalkDir(snapshot, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(path, 0700)
			}
			return nil
		})
	})
	tree, e := sourcebusiness.PreserveTree(ctx, sourcebusiness.TreeContract{Provider: "dsh-video-editor-media-history", SourceRevision: revision, RootRelative: relative, MaximumFiles: 3, MaximumBytes: 1 << 20, MaximumFileBytes: 1 << 20}, sourcebusiness.TreeRequest{SnapshotRoot: snapshot, Manifest: sourcebusiness.FileEvidence{Path: manifest, Bytes: int64(len(manifestRaw)), SHA256: manifestSHA}, Destination: filepath.Join(target, "source-video-media")})
	if e != nil {
		t.Fatal(e)
	}
	originalSHA := strings.Repeat("b", 64)
	p := publication.Provider{Version: 1, State: "verified_stopped", Application: "dsh-video-editor", Instance: "instance", AccountID: "owner", Source: originals.Source{Revision: revision, ManifestSHA256: manifestSHA}}
	index := SourceMediaIndex{Version: 1, Owner: "owner", Instance: p.Instance, ManifestSHA256: manifestSHA, DatabaseSHA256: strings.Repeat("c", 64), TreeSHA256: tree.PlanSHA256, Files: []SourceMediaFile{{Project: "project", Asset: "original", Variant: "thumbnail", Fingerprint: "source-fingerprint", RelativePath: fileRelative, OriginalSHA256: originalSHA, Descriptor: DerivedFile{Filename: filepath.Base(fileRelative), MIME: "image/png", SHA256: hash, ByteSize: int64(len(raw))}}}}
	if e = privatefile.JSON(filepath.Join(target, "source-video-media.json"), index); e != nil {
		t.Fatal(e)
	}
	s, e := OpenSourceMedia(ctx, target, p)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	check := func(context.Context) error { return nil }
	open := func(owner, fingerprint, original string) (MediaVariant, error) {
		return s.Open(ctx, owner, "project", "original", "thumbnail", filepath.Base(fileRelative), fingerprint, original, check)
	}
	v, e := open("owner", "source-fingerprint", originalSHA)
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(v.File)
	v.File.Close()
	if e != nil || !bytes.Equal(got, raw) {
		t.Fatal("retained derivative changed", e)
	}
	for _, scope := range [][3]string{{"foreign", "source-fingerprint", originalSHA}, {"owner", "changed", originalSHA}, {"owner", "source-fingerprint", strings.Repeat("d", 64)}} {
		if v, e := open(scope[0], scope[1], scope[2]); e == nil || v.File != nil {
			t.Fatal("scope drift returned bytes")
		}
	}
	f := filepath.Join(target, "source-video-media/files", fileRelative)
	if e = os.Chmod(f, 0600); e != nil {
		t.Fatal(e)
	}
	broken := bytes.Clone(raw)
	broken[len(broken)-1] ^= 1
	os.WriteFile(f, broken, 0600)
	if v, e := open("owner", "source-fingerprint", originalSHA); e == nil || v.File != nil {
		t.Fatal("corruption returned bytes")
	}
}
