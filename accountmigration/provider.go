// Package accountmigration registers the application's stopped storage adapter.
package accountmigration

import (
	"github.com/future-props-lab/fpl-core/packages/go/accountmerge"
	"github.com/future-props-lab/video-editor/internal/schema"
)

func Provider() accountmerge.Provider {
	return accountmerge.Provider{App: "dsh-video-editor", Service: "video", Projects: "video_editor_projects", Port: 9362, Open: schema.Open, Restricted: []string{}}
}
