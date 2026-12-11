package exporting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// FileJournal holds private observation evidence, never execution authority.
// It is scoped under an explicitly initialized provider rendering directory.
// No confirmed/unknown output is automatically deleted on startup or Close.
type FileJournal struct {
	root      string
	mu        sync.Mutex
	directory *privatefile.Directory
	files     *os.Root
	closed    bool
}

func NewFileJournal(root string) (*FileJournal, error) {
	checked, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	return &FileJournal{root: checked}, nil
}
func exportJournalID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}
func (j *FileJournal) open(create bool) error {
	if j.closed {
		return os.ErrClosed
	}
	if j.directory != nil {
		return nil
	}
	directory, err := privatefile.OpenDirectory(j.root, ".go-video-export-v1", create)
	if err != nil {
		return err
	}
	path := filepath.Join(j.root, ".go-video-export-v1")
	if _, err = privatefile.CheckRoot(path); err != nil {
		directory.Close()
		return err
	}
	files, err := os.OpenRoot(path)
	if err != nil {
		directory.Close()
		return err
	}
	j.directory, j.files = directory, files
	return nil
}
func (j *FileJournal) OpenOutput(ctx context.Context, id string) (*os.File, error) {
	if !exportJournalID(id) {
		return nil, fmt.Errorf("invalid private export identity")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.open(true); err != nil {
		return nil, err
	}
	file, err := j.files.OpenFile(id+".mp4", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	directory, err := j.files.Open(".")
	if err == nil {
		err = directory.Sync()
		directory.Close()
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
func observationIdentity(raw []byte) (string, string, error) {
	var wrapper struct {
		Version int             `json:"version"`
		Binding json.RawMessage `json:"binding"`
		Nonce   string          `json:"nonce"`
	}
	if json.Unmarshal(raw, &wrapper) != nil || wrapper.Version != 1 || len(wrapper.Nonce) != 64 || len(wrapper.Binding) == 0 {
		return "", "", fmt.Errorf("invalid private export observation")
	}
	return string(wrapper.Binding), wrapper.Nonce, nil
}
func (j *FileJournal) Save(ctx context.Context, id string, raw []byte) error {
	if !exportJournalID(id) || len(raw) > 1<<20 {
		return fmt.Errorf("invalid private export evidence size or identity")
	}
	var identity struct{ Binding struct{ Task string } }
	if json.Unmarshal(raw, &identity) != nil || identity.Binding.Task != id {
		return fmt.Errorf("private export observation identity mismatch")
	}
	binding, nonce, err := observationIdentity(raw)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err = j.open(true); err != nil {
		return err
	}
	_, err = j.directory.Replace(ctx, id+".json", bytes.NewReader(raw), 1<<20, func(prior *os.File) error {
		if prior == nil {
			return nil
		}
		before, err := io.ReadAll(io.LimitReader(prior, 65537))
		if err != nil {
			return err
		}
		oldBinding, oldNonce, err := observationIdentity(before)
		if err != nil {
			return err
		}
		if oldBinding != binding || oldNonce != nonce {
			return fmt.Errorf("private export observation binding changed")
		}
		return nil
	})
	return err
}
func (j *FileJournal) Walk(ctx context.Context, consume func(string, []byte) error) error {
	j.mu.Lock()
	if err := j.open(false); err != nil {
		j.mu.Unlock()
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	dir, err := j.files.Open(".")
	if err != nil {
		j.mu.Unlock()
		return err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	j.mu.Unlock()
	if err != nil {
		return err
	}
	if len(entries) > 20000 {
		return fmt.Errorf("private export recovery requires bounded manual review")
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		id := strings.TrimSuffix(name, ".json")
		if name == id || !exportJournalID(id) {
			continue
		}
		j.mu.Lock()
		if err = j.open(false); err != nil {
			j.mu.Unlock()
			return err
		}
		file, err := j.directory.Open(name, 1<<20)
		j.mu.Unlock()
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			return err
		}
		if err = consume(id, raw); err != nil {
			return err
		}
	}
	return nil
}
func (j *FileJournal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	var err error
	if j.directory != nil {
		err = j.directory.Close()
		j.directory = nil
	}
	if j.files != nil {
		other := j.files.Close()
		j.files = nil
		if err == nil {
			err = other
		}
	}
	return err
}

// ConfirmCompleted removes only this controller's exact private duplicate after
// the original publication and source settlement have both acknowledged success.
// Failure/unknown files and all private observation records remain untouched.
func (j *FileJournal) ConfirmCompleted(ctx context.Context, id string, output Output) error {
	if !exportJournalID(id) || output.Partial || output.Truncated || output.ByteSize <= 0 || !digestPattern.MatchString(output.SHA256) {
		return fmt.Errorf("unconfirmed private movie cleanup")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.open(false); err != nil {
		return err
	}
	return j.directory.RemoveFile(ctx, id+".mp4", func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Size() != output.ByteSize {
			return fmt.Errorf("private movie changed before cleanup")
		}
		hash := sha256.New()
		count, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(file, 0, output.ByteSize)})
		if err != nil {
			return err
		}
		if count != output.ByteSize || hex.EncodeToString(hash.Sum(nil)) != output.SHA256 {
			return fmt.Errorf("private movie digest changed before cleanup")
		}
		return nil
	})
}

// ReadCache holds the private FD and verifies complete bytes against the exact
// observed descriptor; callers authenticate and check timeline identity first.
func (j *FileJournal) ReadCache(ctx context.Context, id string, output Output) (*os.File, error) {
	if !exportJournalID(id) || output.ByteSize <= 0 || output.Partial || output.Truncated {
		return nil, fmt.Errorf("invalid cache descriptor")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.open(false); err != nil {
		return nil, err
	}
	file, err := j.directory.Open(id+".mp4", output.ByteSize)
	if err != nil {
		return nil, err
	}
	stat, err := file.Stat()
	if err != nil || stat.Size() != output.ByteSize {
		file.Close()
		return nil, fmt.Errorf("cache size changed")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(file, 0, output.ByteSize+1)})
	if err != nil || n != output.ByteSize || hex.EncodeToString(hash.Sum(nil)) != output.SHA256 {
		file.Close()
		return nil, fmt.Errorf("cache digest changed")
	}
	return file, nil
}

func (j *FileJournal) ReadObservation(ctx context.Context, id string) ([]byte, error) {
	if !exportJournalID(id) {
		return nil, fmt.Errorf("invalid private export identity")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.open(false); err != nil {
		return nil, err
	}
	file, err := j.directory.Open(id+".json", 1<<20)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}
