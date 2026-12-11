package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/google/uuid"
	"os"
	"strings"
)

// Segment manifest and receipt retain the existing sorted source descriptions.
func segmentDescriptionDigest(outputs []exporting.SegmentOutput) (string, error) {
	files := []protocol.SegmentDescription{}
	for _, o := range outputs {
		files = append(files, protocol.SegmentDescription{Filename: o.Filename, MIME: "video/mp4", Bytes: o.Bytes, SHA: o.SHA})
	}
	return (protocol.SegmentManifest{Files: files}).Digest()
}
func (r *VideoPublicationRepository) PriorSegments(ctx context.Context, owner, project, task string, outputs []exporting.SegmentOutput) ([]exporting.PublishedSegment, error) {
	return priorSegments(ctx, r.db, owner, project, task, outputs)
}
func priorSegments(ctx context.Context, q query, owner, project, task string, outputs []exporting.SegmentOutput) ([]exporting.PublishedSegment, error) {
	var p, fp, raw string
	err := q.QueryRowContext(ctx, `SELECT project_id,fingerprint,result FROM asset_video_file_write_receipts WHERE owner_user_id=? AND request_id=?`, owner, exporting.SegmentReceiptID(task)).Scan(&p, &fp, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	expected, err := segmentDescriptionDigest(outputs)
	if err != nil {
		return nil, err
	}
	var result []exporting.PublishedSegment
	if p != project || fp != expected || json.Unmarshal([]byte(raw), &result) != nil || len(result) != len(outputs) {
		return nil, fault.New(409, "segment_receipt_invalid", "分段发布回执与原范围不符")
	}
	seen := map[string]bool{}
	for i, item := range result {
		o := outputs[i]
		a := item.Asset
		if seen[a.ID] || a.ID == "" || item.Library || item.SHA != o.SHA || a.ByteSize != o.Bytes || a.MIME != "video/mp4" || a.Kind != "video" || a.OriginalFilename != o.Filename {
			return nil, fault.New(409, "segment_receipt_invalid", "分段原件回执无效")
		}
		seen[a.ID] = true
		result[i].Probe = o.Probe
	}
	return result, nil
}

type VideoSegmentsPublisher struct {
	Repository *VideoPublicationRepository
	Stager     exporting.OriginalStager
	Temporary  string
}

func (p VideoSegmentsPublisher) PublishSegments(ctx context.Context, owner, project, task string, request exporting.Request, output exporting.Output, bundle *os.File, fresh func(context.Context) error) (published []exporting.PublishedSegment, problem error) {
	var probes struct {
		Segments []exporting.SegmentOutput `json:"segments"`
	}
	if json.Unmarshal(output.Probe, &probes) != nil || len(probes.Segments) != len(request.Segments) {
		return nil, &exporting.PublicationNotSubmitted{Cause: fault.New(409, "segment_receipt_invalid", "分段输出描述不完整")}
	}
	if err := assetFresh(ctx, fresh); err != nil {
		return nil, &exporting.PublicationNotSubmitted{Cause: err}
	}
	if previous, err := p.Repository.PriorSegments(ctx, owner, project, task, probes.Segments); err != nil || previous != nil {
		return previous, err
	}
	files, err := zipguard.Open(bundle, output.ByteSize, zipguard.Limits{Entries: 100, ArchiveBytes: 2 << 30, ExpandedBytes: 2 << 30})
	if err != nil {
		return nil, &exporting.PublicationNotSubmitted{Cause: err}
	}
	if len(files) != len(request.Segments) {
		return nil, &exporting.PublicationNotSubmitted{Cause: fault.New(409, "segment_receipt_invalid", "分段归档包含额外文件")}
	}
	leases := []exporting.OriginalLease{}
	records := []assets.Asset{}
	discard := true
	defer func() {
		for _, lease := range leases {
			if discard {
				problem = errors.Join(problem, lease.DiscardKnownRollback(context.WithoutCancel(ctx)))
			}
			problem = errors.Join(problem, lease.Close())
		}
	}()
	for i, o := range probes.Segments {
		if o.Filename != request.Segments[i].Filename || o.Bytes <= 0 || !validSHA(o.SHA) || !json.Valid(o.Probe) {
			return nil, &exporting.PublicationNotSubmitted{Cause: fault.New(409, "segment_receipt_invalid", "分段描述无效")}
		}
		leaf := exporting.SegmentMember(i, o.Filename)
		file, err := os.CreateTemp(p.Temporary, "segment-publish-")
		if err != nil {
			return nil, &exporting.PublicationNotSubmitted{Cause: err}
		}
		file.Chmod(0600)
		err = zipguard.Copy(ctx, files[leaf], file, o.Bytes)
		if err == nil {
			err = file.Sync()
		}
		if err != nil {
			file.Close()
			os.Remove(file.Name())
			return nil, &exporting.PublicationNotSubmitted{Cause: err}
		}
		scope := exporting.StageRequest{Owner: owner, Project: project, RequestID: strings.ReplaceAll(uuid.NewSHA1(uuid.MustParse(task), []byte(leaf)).String(), "-", ""), Filename: o.Filename, MIME: "video/mp4", SHA256: o.SHA, ByteSize: o.Bytes}
		if err = exporting.VerifyOutputOriginal(ctx, scope, file); err != nil {
			file.Close()
			os.Remove(file.Name())
			return nil, &exporting.PublicationNotSubmitted{Cause: err}
		}
		lease, err := p.Stager.Prepare(ctx, scope, file)
		file.Close()
		os.Remove(file.Name())
		if lease != nil {
			leases = append(leases, lease)
		}
		if err != nil {
			return nil, &exporting.PublicationNotSubmitted{Cause: err}
		}
		if lease == nil {
			return nil, &exporting.PublicationNotSubmitted{Cause: fault.New(503, "segment_publication_unavailable", "分段暂存未确认")}
		}
		record := lease.Record()
		record.DisplayName = contracts.DefaultAssetDisplayName(o.Filename)
		if err = exporting.ValidatePublicationRecord(scope, record); err != nil {
			return nil, &exporting.PublicationNotSubmitted{Cause: err}
		}
		records = append(records, record)
	}
	if err = assetFresh(ctx, fresh); err != nil {
		return nil, &exporting.PublicationNotSubmitted{Cause: err}
	}
	fingerprint, err := segmentDescriptionDigest(probes.Segments)
	if err != nil {
		return nil, &exporting.PublicationNotSubmitted{Cause: err}
	}
	created := false
	err = sqlite.Transaction(ctx, p.Repository.db, func(tx *sql.Tx) error {
		prior, err := priorSegments(ctx, tx, owner, project, task, probes.Segments)
		if err != nil {
			return err
		}
		if prior != nil {
			published = prior
			return nil
		}
		if err = videoProjectWritable(ctx, tx, owner, project); err != nil {
			return err
		}
		for i, a := range records {
			if err = exportWriteOne(ctx, tx, `INSERT INTO visual_assets(id,owner_user_id,video_editor_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,0,?,?)`, a.ID, owner, project, a.OriginalFilename, a.DisplayName, a.StorageKey, a.StorageVersion, a.Kind, a.MIMEType, a.ByteSize, a.CreatedAt, a.UpdatedAt); err != nil {
				return err
			}
			published = append(published, exporting.PublishedSegment{Asset: exporting.Published(a), SHA: probes.Segments[i].SHA, Probe: probes.Segments[i].Probe})
		}
		receipt := append([]exporting.PublishedSegment{}, published...)
		for i := range receipt {
			receipt[i].Probe = nil
		}
		raw, _ := json.Marshal(receipt)
		if err = exportWriteOne(ctx, tx, `INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)`, owner, exporting.SegmentReceiptID(task), project, fingerprint, string(raw)); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		published = nil
		var unknown *sqlite.CommitError
		if errors.As(err, &unknown) {
			discard = false
			return nil, err
		}
		return nil, &exporting.PublicationRollback{Cause: err}
	}
	if created {
		discard = false
		for _, lease := range leases {
			problem = errors.Join(problem, lease.Committed(context.WithoutCancel(ctx)))
		}
	}
	return published, problem
}
