package projectassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// SourceMediaIndex is an explicit stopped import receipt, never a task result.
// Old processing tasks remain untouched and cannot be replayed by this reader.
type SourceMediaIndex struct {
	Version                                                     int
	Owner, Instance, ManifestSHA256, DatabaseSHA256, TreeSHA256 string
	Files                                                       []SourceMediaFile
}
type SourceMediaFile struct {
	Project, Asset, Variant, Fingerprint, RelativePath, OriginalSHA256 string
	Descriptor                                                         DerivedFile
}
type SourceMedia struct {
	parent *privatefile.Directory
	index  SourceMediaIndex
	raw    []byte
	root   string
	items  map[string]SourceMediaFile
}

func sourceMediaKey(project, asset, variant string) string {
	return project + "\x00" + asset + "\x00" + variant
}
func OpenSourceMedia(ctx context.Context, root string, p publication.Provider) (*SourceMedia, error) {
	path := filepath.Join(root, "source-video-media.json")
	raw, e := privatefile.Read(path, 8<<20)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var index SourceMediaIndex
	if json.Unmarshal(raw, &index) != nil || index.Version != 1 || p.Application != "dsh-video-editor" || p.State != "verified_stopped" || index.Owner != p.AccountID || index.Instance != p.Instance || index.ManifestSHA256 != p.Source.ManifestSHA256 || len(index.Files) > 100000 {
		return nil, mediaInvalid("历史派生文件范围不符")
	}
	receipt, e := sourcebusiness.VerifyTree(ctx, filepath.Join(root, "source-video-media"), index.TreeSHA256)
	if e != nil || receipt.SourceRevision != p.Source.Revision || receipt.Provider != "dsh-video-editor-media-history" || receipt.ManifestSHA256 != index.ManifestSHA256 || receipt.Symlinks != 0 {
		return nil, mediaInvalid("历史派生文件保全证明不符")
	}
	parent, e := privatefile.OpenDirectory(root, "source-video-media/files", false)
	if e != nil {
		return nil, e
	}
	s := &SourceMedia{parent: parent, index: index, raw: raw, root: root, items: map[string]SourceMediaFile{}}
	for _, v := range index.Files {
		key := sourceMediaKey(v.Project, v.Asset, v.Variant)
		if !filepath.IsLocal(v.RelativePath) || filepath.ToSlash(filepath.Clean(v.RelativePath)) != v.RelativePath || filepath.Base(v.RelativePath) != v.Descriptor.Filename || !mediaHash.MatchString(v.Descriptor.SHA256) || !mediaHash.MatchString(v.OriginalSHA256) || v.Descriptor.ByteSize <= 0 || v.Descriptor.ByteSize > 2<<30 || s.items[key].Asset != "" {
			parent.Close()
			return nil, mediaInvalid("历史派生文件清单无效")
		}
		switch v.Variant {
		case "proxy":
			if v.Descriptor.MIME != "video/mp4" {
				parent.Close()
				return nil, mediaInvalid("历史代理格式不符")
			}
		case "thumbnail", "waveform":
			if v.Descriptor.MIME != "image/png" {
				parent.Close()
				return nil, mediaInvalid("历史图片格式不符")
			}
		default:
			parent.Close()
			return nil, mediaInvalid("历史派生类型无效")
		}
		s.items[key] = v
	}
	return s, nil
}
func (s *SourceMedia) Close() error {
	if s == nil {
		return nil
	}
	return s.parent.Close()
}
func (s *SourceMedia) Open(ctx context.Context, owner, project, asset, variant, filename, fingerprint, originalSHA string, check func(context.Context) error) (MediaVariant, error) {
	if s == nil || s.parent == nil || check == nil || owner != s.index.Owner {
		return MediaVariant{}, mediaUnavailable()
	}
	v, ok := s.items[sourceMediaKey(project, asset, variant)]
	if !ok || v.Descriptor.Filename != filename || v.Fingerprint != fingerprint || v.OriginalSHA256 != originalSHA {
		return MediaVariant{}, mediaInvalid("历史派生文件与当前原件或元数据不符")
	}
	verify := func(ctx context.Context) error {
		raw, e := privatefile.Read(filepath.Join(s.root, "source-video-media.json"), 8<<20)
		if e != nil || string(raw) != string(s.raw) {
			return mediaInvalid("历史派生文件回执已变化")
		}
		return check(ctx)
	}
	if e := verify(ctx); e != nil {
		return MediaVariant{}, e
	}
	directory := s.parent
	var opened []*privatefile.Directory
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			opened[i].Close()
		}
	}()
	for _, part := range strings.Split(filepath.ToSlash(filepath.Dir(v.RelativePath)), "/") {
		if part == "." {
			continue
		}
		child, e := directory.Child(part, false)
		if e != nil {
			return MediaVariant{}, e
		}
		opened = append(opened, child)
		directory = child
	}
	f, e := directory.Open(filepath.Base(v.RelativePath), v.Descriptor.ByteSize)
	if e != nil {
		return MediaVariant{}, e
	}
	fail := func(e error) (MediaVariant, error) { f.Close(); return MediaVariant{}, e }
	version, e := mediaVersion(f)
	if e != nil || version.info.Size() != v.Descriptor.ByteSize {
		return fail(mediaInvalid("历史派生文件长度变化"))
	}
	if _, e = mediafile.ValidateOriginalReader(ctx, v.Descriptor.Filename, v.Descriptor.MIME, f, v.Descriptor.ByteSize, v.Descriptor.ByteSize); e != nil {
		return fail(e)
	}
	h := sha256.New()
	n, e := io.Copy(h, mediaContextReader{ctx, io.NewSectionReader(f, 0, v.Descriptor.ByteSize)})
	if e != nil {
		return fail(e)
	}
	if n != v.Descriptor.ByteSize || hex.EncodeToString(h.Sum(nil)) != v.Descriptor.SHA256 {
		return fail(mediaInvalid("历史派生文件摘要变化"))
	}
	if e = version.matches(f); e != nil {
		return fail(e)
	}
	if e = verify(ctx); e != nil {
		return fail(e)
	}
	return MediaVariant{File: f, Descriptor: v.Descriptor, Check: verify}, nil
}
