package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"io"
	"os"
	"strings"
)

type SegmentBundles struct {
	Projects     *Projects
	Publications *VideoPublicationRepository
	Originals    *assets.Store
	Temporary    string
}

func (s SegmentBundles) Download(ctx context.Context, owner, project, taskID string, fresh func(context.Context) error) (*os.File, error) {
	task, err := s.Projects.ProjectHistoricalTask(ctx, owner, project, "segment_export", taskID)
	if err != nil {
		return nil, err
	}
	if task.Status != "completed" {
		return nil, fault.New(409, "export_not_ready", "分段导出尚未完成")
	}
	var detail struct {
		Local    []exporting.PublishedSegment `json:"nativeLocalSegments"`
		Segments []struct {
			Asset    string `json:"assetId"`
			Status   string
			Filename string `json:"outputFilename"`
		}
	}
	if json.Unmarshal(task.Detail, &detail) != nil || len(detail.Segments) == 0 || len(detail.Segments) > 100 {
		return nil, fault.New(409, "segment_receipt_invalid", "分段导出回执无效")
	}
	var projectID, raw string
	if err = s.Publications.db.QueryRowContext(ctx, `SELECT project_id,result FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, owner, exporting.SegmentReceiptID(taskID)).Scan(&projectID, &raw); err != nil {
		return nil, err
	}
	var receipt []exporting.PublishedSegment
	if projectID != project || json.Unmarshal([]byte(raw), &receipt) != nil || len(receipt) != len(detail.Segments) {
		return nil, fault.New(409, "segment_receipt_invalid", "分段发布回执与任务不符")
	}
	if len(detail.Local) > 0 {
		for i := range detail.Local {
			detail.Local[i].Probe = nil
		}
		expected, _ := json.Marshal(receipt)
		actual, _ := json.Marshal(detail.Local)
		if !bytes.Equal(expected, actual) {
			return nil, segmentUnknown()
		}
		for i, p := range detail.Local {
			detail.Segments[i].Asset = p.Asset.ID
		}
	}
	file, err := os.CreateTemp(s.Temporary, "segment-download-")
	if err != nil {
		return nil, err
	}
	file.Chmod(0600)
	success := false
	defer func() {
		if !success {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	z := zip.NewWriter(file)
	var total int64
	for i, item := range receipt {
		selected := detail.Segments[i]
		a := item.Asset
		if selected.Status != "completed" || selected.Asset != a.ID || selected.Filename != a.OriginalFilename || !validSHA(item.SHA) || a.Kind != "video" || a.MIME != "video/mp4" || a.ByteSize < 1 || a.ByteSize > (2<<30)-total {
			return nil, fault.New(409, "segment_receipt_invalid", "分段原件范围无效")
		}
		total += a.ByteSize
		input, record, err := s.Originals.Content(ctx, owner, a.ID)
		if err != nil {
			return nil, err
		}
		scopeOK := record.VideoProjectID.Valid && record.VideoProjectID.String == project && !record.ProjectID.Valid && !record.GalgameProjectID.Valid && !record.MotionProjectID.Valid
		if item.Library {
			scopeOK = !record.VideoProjectID.Valid && !record.ProjectID.Valid && !record.GalgameProjectID.Valid && !record.MotionProjectID.Valid
		}
		if record.OwnerID != owner || !scopeOK || record.ByteSize != a.ByteSize {
			input.Close()
			return nil, fault.New(409, "segment_receipt_invalid", "分段原件归属已变化")
		}
		name := exporting.SegmentMember(i, a.OriginalFilename)
		if a.OriginalFilename != exporting.SegmentName(strings.TrimSuffix(a.OriginalFilename, ".mp4")) {
			input.Close()
			return nil, fault.New(409, "segment_receipt_invalid", "分段文件名无效")
		}
		entry, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			input.Close()
			return nil, err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(hash, entry), segmentReader{ctx, io.NewSectionReader(input, 0, a.ByteSize+1)})
		input.Close()
		if err != nil {
			return nil, err
		}
		if n != a.ByteSize || hex.EncodeToString(hash.Sum(nil)) != item.SHA {
			return nil, fault.New(409, "segment_receipt_invalid", "分段原件摘要已变化")
		}
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	if err = file.Sync(); err != nil {
		return nil, err
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return nil, err
	}
	file.Seek(0, 0)
	success = true
	return file, nil
}

type segmentReader struct {
	context.Context
	io.Reader
}

func (r segmentReader) Read(b []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func validSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
