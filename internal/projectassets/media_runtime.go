package projectassets

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const mediaRuntimeNamespace = "go-project-assets-v1"

var mediaRuntimeMarker = []byte(`{"schema_version":1,"service":"video","component":"native-project-assets","version":1}`)

type MediaRuntime struct {
	Root, Engine, Temporary string
	Artifacts               *MediaArtifacts
	Journal                 *ProjectAssetJournal
}

func (r *MediaRuntime) Close() error { return errors.Join(r.Artifacts.Close(), r.Journal.Close()) }

// PrepareMediaRuntime allocates only a new Go-owned operational namespace under
// an already initialized rendering root. It neither creates business databases
// nor adopts an existing unmarked/partial directory. Unknown preparation stays.
func PrepareMediaRuntime(ctx context.Context, renderingRoot string) (*MediaRuntime, error) {
	canonical, err := privatefile.CheckRoot(renderingRoot)
	if err != nil {
		return nil, err
	}
	parent, err := privatefile.OpenDirectory(filepath.Dir(canonical), filepath.Base(canonical), false)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	namespace, err := parent.Child(mediaRuntimeNamespace, false)
	if errors.Is(err, os.ErrNotExist) {
		random := make([]byte, 16)
		if _, err = rand.Read(random); err != nil {
			return nil, err
		}
		prepared := "go-project-assets-prepared-" + hex.EncodeToString(random)
		next, err := parent.Child(prepared, true)
		if err != nil {
			return nil, err
		}
		defer next.Close()
		if names, err := next.Names(); err != nil || len(names) != 0 {
			return nil, mediaInvalid("媒体运行准备目录已存在或不可用")
		}
		if _, err = next.Replace(ctx, "component.json", bytes.NewReader(mediaRuntimeMarker), 2048, func(existing *os.File) error {
			if existing != nil {
				return mediaInvalid("不能覆盖未知运行组件")
			}
			return nil
		}); err != nil {
			return nil, err
		}
		for _, leaf := range []string{"engine", "artifacts", "journal", "temporary"} {
			child, err := next.Child(leaf, true)
			if err != nil {
				return nil, err
			}
			child.Close()
		}
		if err = parent.PublishDirectory(ctx, prepared, mediaRuntimeNamespace, func() error { return ctx.Err() }); err != nil {
			// A concurrent successful preparation is acceptable only after checking its
			// exact component marker and all required leaves below.
			namespace, err = parent.Child(mediaRuntimeNamespace, false)
			if err != nil {
				return nil, err
			}
		} else {
			namespace, err = parent.Child(mediaRuntimeNamespace, false)
			if err != nil {
				return nil, err
			}
		}
	}
	if err != nil {
		return nil, err
	}
	defer namespace.Close()
	marker, err := namespace.Open("component.json", 2048)
	if err != nil {
		return nil, mediaInvalid("现有媒体运行目录缺少已知标记，未收养")
	}
	raw, err := io.ReadAll(marker)
	marker.Close()
	if err != nil || !bytes.Equal(raw, mediaRuntimeMarker) {
		return nil, mediaInvalid("现有媒体运行组件未知，保留后核对")
	}
	for _, leaf := range []string{"engine", "artifacts", "journal", "temporary"} {
		child, err := namespace.Child(leaf, false)
		if err != nil {
			return nil, mediaInvalid("现有媒体运行组件缺少必需目录，未补造")
		}
		child.Close()
	}
	artifacts, err := OpenMediaArtifacts(canonical, mediaRuntimeNamespace+"/artifacts")
	if err != nil {
		return nil, err
	}
	journal, err := OpenProjectAssetJournal(canonical, mediaRuntimeNamespace, "journal")
	if err != nil {
		artifacts.Close()
		return nil, err
	}
	root := filepath.Join(canonical, mediaRuntimeNamespace)
	return &MediaRuntime{Root: root, Engine: filepath.Join(root, "engine"), Temporary: filepath.Join(root, "temporary"), Artifacts: artifacts, Journal: journal}, nil
}
