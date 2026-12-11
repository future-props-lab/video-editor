package projectassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const journalLimit int64 = 2 << 20

var journalKey = regexp.MustCompile(`^(intake|registration|media|custody|retry)-[A-Za-z0-9_-]{1,64}$`)

type JournalRecord struct {
	Key, SHA256 string
	Raw         []byte
}
type ProjectAssetJournal struct {
	directory, parent *privatefile.Directory
	leaf              string
}

func OpenProjectAssetJournal(root, namespace, leaf string) (*ProjectAssetJournal, error) {
	parent, err := privatefile.OpenDirectory(root, namespace, false)
	if err != nil {
		return nil, err
	}
	directory, err := parent.Child(leaf, false)
	if err != nil {
		parent.Close()
		return nil, err
	}
	return &ProjectAssetJournal{directory: directory, parent: parent, leaf: leaf}, nil
}
func (j *ProjectAssetJournal) Close() error {
	return errors.Join(j.directory.Close(), j.parent.Close())
}
func journalHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func (j *ProjectAssetJournal) Read(ctx context.Context, key string) (JournalRecord, error) {
	if j == nil || j.directory == nil || !journalKey.MatchString(key) {
		return JournalRecord{}, mediaInvalid("素材journal键无效")
	}
	file, err := j.directory.Open(key, journalLimit)
	if err != nil {
		return JournalRecord{}, err
	}
	defer file.Close()
	version, err := mediaVersion(file)
	if err != nil {
		return JournalRecord{}, err
	}
	if version.info.Mode().Perm()&0077 != 0 {
		return JournalRecord{}, mediaInvalid("素材journal权限无效")
	}
	raw, err := io.ReadAll(mediaContextReader{ctx, file})
	if err != nil {
		return JournalRecord{}, err
	}
	if err = version.matches(file); err != nil {
		return JournalRecord{}, err
	}
	return JournalRecord{key, journalHash(raw), raw}, nil
}

// Put uses the previous private file digest as CAS. A delayed callback cannot
// overwrite a later observation, and a missing/unknown record is never adopted.
func (j *ProjectAssetJournal) Put(ctx context.Context, key string, raw []byte, previous string) (JournalRecord, error) {
	if j == nil || j.directory == nil || !journalKey.MatchString(key) || len(raw) == 0 || len(raw) > int(journalLimit) || previous != "" && !mediaHash.MatchString(previous) {
		return JournalRecord{}, mediaInvalid("素材journal写入范围无效")
	}
	immutable := append([]byte{}, raw...)
	_, err := j.directory.Replace(ctx, key, bytes.NewReader(immutable), journalLimit, func(current *os.File) error {
		if current == nil {
			if previous == "" {
				return nil
			}
			return fault.New(409, "journal_conflict", "素材journal已缺失，保留原观察")
		}
		if previous == "" {
			return fault.New(409, "journal_conflict", "素材journal已存在，不能收养")
		}
		raw, err := io.ReadAll(io.LimitReader(mediaContextReader{ctx, current}, journalLimit+1))
		if err != nil {
			return err
		}
		if len(raw) > int(journalLimit) || journalHash(raw) != previous {
			return fault.New(409, "journal_conflict", "旧素材观察不能覆盖新journal")
		}
		return nil
	})
	if err != nil {
		return JournalRecord{}, err
	}
	return JournalRecord{key, journalHash(immutable), immutable}, nil
}

// Records lists only this component's known keys. Unknown leaves fail closed;
// no startup caller may turn them into execution or clean them by age.
func (j *ProjectAssetJournal) Records(ctx context.Context) ([]JournalRecord, error) {
	if j == nil || j.parent == nil {
		return nil, mediaUnavailable()
	}
	fresh, err := j.parent.Child(j.leaf, false)
	if err != nil {
		return nil, err
	}
	defer fresh.Close()
	names, err := fresh.Names()
	if err != nil {
		return nil, err
	}
	if len(names) > 10000 {
		return nil, mediaInvalid("素材journal记录超过启动核对容量")
	}
	records := make([]JournalRecord, 0, len(names))
	for _, key := range names {
		if !journalKey.MatchString(key) {
			return nil, mediaInvalid("素材journal包含未知记录，保留后核对")
		}
		record, err := j.Read(ctx, key)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	sortJournal(records)
	return records, nil
}
func (j *ProjectAssetJournal) RemoveKnown(ctx context.Context, key, sha string) error {
	record, err := j.Read(ctx, key)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if record.SHA256 != sha {
		return fault.New(409, "journal_conflict", "不能移除已变化的素材证据")
	}
	return j.directory.RemoveFile(ctx, key, func(current *os.File) error {
		if current == nil {
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(mediaContextReader{ctx, current}, journalLimit+1))
		if err != nil {
			return err
		}
		if len(raw) > int(journalLimit) || journalHash(raw) != sha {
			return fault.New(409, "journal_conflict", "素材证据读取后已变化")
		}
		return nil
	})
}
func sortJournal(records []JournalRecord) {
	sort.Slice(records, func(i, k int) bool { return records[i].Key < records[k].Key })
}
