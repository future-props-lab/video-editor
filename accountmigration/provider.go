// Package accountmigration registers the application's stopped storage adapter.
package accountmigration

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/accountmerge"
	"github.com/future-props-lab/video-editor/internal/schema"
	"github.com/future-props-lab/video-editor/internal/storage"
)

func Provider() accountmerge.Provider {
	return accountmerge.Provider{App: "dsh-video-editor", Service: "video", Projects: "video_editor_projects", Port: 9362, Open: schema.Open, UpgradeBusiness: schema.Upgrade, Restricted: []string{}, PreserveOwnership: []string{"video_go_export_attempts_v1", "video_go_export_removals_v1", "video_go_segment_handoffs_v1"}, PrepareTransfer: archiveHistory}
}

func archiveHistory(ctx context.Context, root, source, target string) error {
	db, err := schema.Open(ctx, root, "video")
	if err != nil {
		return err
	}
	defer db.Close()
	if err = storage.ArchiveAccountMediaHistory(ctx, db, root, source, target); err != nil {
		return err
	}
	return storage.ArchiveAccountExportHistory(ctx, db, root, source, target)
}
