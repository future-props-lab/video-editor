package exporting

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"path/filepath"
)

// Ready inspects configured local inputs only. It starts no Python/ffmpeg
// process and creates no task, staging directory, or replacement data root.
func (e *Engine) Ready() error {
	if e == nil || e.originals == nil || !filepath.IsAbs(e.config.Python) || !filepath.IsAbs(e.config.Script) || !filepath.IsAbs(e.config.ToolDirectory) {
		return engineUnavailable()
	}
	if _, err := privatefile.CheckRoot(e.config.Staging); err != nil {
		return engineUnavailable()
	}
	for _, path := range []string{e.config.Python, filepath.Join(e.config.ToolDirectory, "ffmpeg"), filepath.Join(e.config.ToolDirectory, "ffprobe")} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return engineUnavailable()
		}
	}
	info, err := os.Lstat(e.config.Script)
	if err != nil || !info.Mode().IsRegular() {
		return engineUnavailable()
	}
	return nil
}
