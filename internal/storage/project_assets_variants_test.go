package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
)

func TestActualProjectMediaVariantRequiresOriginalScopeAndDurableOwnedReceipt(t *testing.T) {
	s, h, manager, fixture := mediaManagerFixture(t)
	ctx := context.Background()
	if err := manager.Start(h, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitOwnedMedia(t, manager, h); err != nil {
		t.Fatal(err)
	}
	reader := ProjectAssetVariants{Store: s, Originals: fixture.config.Originals, Artifacts: fixture.config.Artifacts, Journal: fixture.config.Journal}
	opened, err := reader.OpenVariant(ctx, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, "thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	defer opened.File.Close()
	if err = opened.Check(ctx); err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	count, err := io.Copy(hash, opened.File)
	if err != nil || count != opened.Descriptor.ByteSize || hex.EncodeToString(hash.Sum(nil)) != opened.Descriptor.SHA256 {
		t.Fatal(count, err)
	}
	if _, err = reader.OpenVariant(ctx, "other", h.plan.Project, h.plan.Descriptor.AssetID, "thumbnail"); err == nil {
		t.Fatal("foreign owner read derivative")
	}
	if _, err = reader.OpenVariant(ctx, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, "../thumbnail"); err == nil {
		t.Fatal("variant escaped finite scope")
	}
	if _, err = s.db.Exec(`UPDATE video_editor_asset_metadata SET thumbnail_filename='different.png' WHERE asset_id=?`, h.plan.Descriptor.AssetID); err != nil {
		t.Fatal(err)
	}
	if err = opened.Check(ctx); err == nil {
		t.Fatal("opened derivative ignored a later metadata change")
	}
	if _, err = s.db.Exec(`UPDATE video_editor_asset_metadata SET thumbnail_filename=? WHERE asset_id=?`, opened.Descriptor.Filename, h.plan.Descriptor.AssetID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE video_go_media_attempts_v1 SET nonce_sha256='bad' WHERE task_id=?`, h.plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = reader.OpenVariant(ctx, h.plan.Owner, h.plan.Project, h.plan.Descriptor.AssetID, "thumbnail"); err == nil {
		t.Fatal("derivative ignored private claim binding")
	}
}
