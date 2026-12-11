package exporting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Interrupted native output is an opaque retained artifact, never a playable
// or published success. Its digest describes exactly the bounded copied bytes.
func capturePrivateExport(ctx context.Context, root, relative string, destination *os.File, maximum int64) (Output, error) {
	return capturePrivateExportNamed(ctx, root, relative, "output.mp4", destination, maximum)
}
func capturePrivateExportNamed(ctx context.Context, root, relative, name string, destination *os.File, maximum int64) (Output, error) {
	directory, err := privatefile.OpenDirectory(root, relative, false)
	if err != nil {
		return Output{}, err
	}
	defer directory.Close()
	file, err := directory.Open(name, 1<<63-1)
	if errors.Is(err, os.ErrNotExist) {
		return Output{}, nil
	}
	if err != nil {
		return Output{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Output{}, err
	}
	if info.Size() == 0 {
		return Output{}, nil
	}
	size := min(info.Size(), maximum)
	if err = destination.Truncate(0); err != nil {
		return Output{}, err
	}
	if _, err = destination.Seek(0, io.SeekStart); err != nil {
		return Output{}, err
	}
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(destination, hash), contextReader{ctx, io.NewSectionReader(file, 0, size)})
	if err != nil {
		return Output{}, err
	}
	if err = destination.Sync(); err != nil {
		return Output{}, err
	}
	return Output{SHA256: hex.EncodeToString(hash.Sum(nil)), ByteSize: count, Partial: true, Truncated: info.Size() > maximum}, nil
}
