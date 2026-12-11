package projectassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type mediaCustody struct {
	Version int               `json:"version"`
	Plan    MediaPlan         `json:"plan"`
	Proof   json.RawMessage   `json:"proof"`
	Outputs map[string]string `json:"outputs"`
	Result  *MediaResult      `json:"result,omitempty"`
	Status  string            `json:"status,omitempty"`
}

var mediaTemporaryLeaf = regexp.MustCompile(`^media-output-[A-Za-z0-9_-]{1,128}$`)

func (m *MediaManager) persistCustody(job *mediaJob, handle OwnedMedia, outputs map[string]*os.File, result *MediaResult, status string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if job.custodyProof == nil {
		proof, err := handle.Receipt(MediaObservation{Status: "unknown", Result: MediaResult{Variants: map[string]DerivedFile{}}, Problem: "本次媒体输出保留供核对，不能作为完成回执"})
		if err != nil {
			return err
		}
		job.custodyProof = proof
	}
	leaves := map[string]string{}
	for variant, file := range outputs {
		leaves[variant] = filepath.Base(file.Name())
	}
	raw, err := json.Marshal(mediaCustody{1, job.plan, job.custodyProof, leaves, result, status})
	if err != nil {
		return err
	}
	written, err := m.config.Journal.Put(ctx, "custody-"+job.plan.ID, raw, job.custodySHA)
	if err != nil {
		return err
	}
	job.custodySHA = written.SHA256
	return nil
}
func (m *MediaManager) readCustody(ctx context.Context, id string) (JournalRecord, mediaCustody, error) {
	record, err := m.config.Journal.Read(ctx, "custody-"+id)
	if err != nil {
		return record, mediaCustody{}, err
	}
	var custody mediaCustody
	decoder := json.NewDecoder(bytes.NewReader(record.Raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&custody) != nil || custody.Version != 1 || custody.Plan.ID != id {
		return record, custody, mediaInvalid("媒体custody记录身份无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return record, custody, mediaInvalid("媒体custody记录有多余内容")
	}
	if _, err = custody.Plan.Bytes(); err != nil {
		return record, custody, err
	}
	var proof struct {
		Version int       `json:"version"`
		Plan    MediaPlan `json:"plan"`
	}
	if json.Unmarshal(custody.Proof, &proof) != nil || proof.Version != 1 {
		return record, custody, mediaInvalid("媒体custody原证明无效")
	}
	a, _ := proof.Plan.Bytes()
	b, _ := custody.Plan.Bytes()
	if !bytes.Equal(a, b) {
		return record, custody, mediaInvalid("媒体custody计划与私有证明不符")
	}
	for variant, leaf := range custody.Outputs {
		if variant != "proxy" && variant != "thumbnail" && variant != "waveform" || !mediaTemporaryLeaf.MatchString(leaf) {
			return record, custody, mediaInvalid("媒体custody输出范围无效")
		}
	}
	return record, custody, nil
}

// resumeCustody is explicit result delivery with fresh owner authorization. It
// reads existing FDs only; it never calls the renderer or creates Issue rights.
func (m *MediaManager) resumeCustody(ctx context.Context, owner, project, id string, fresh func(context.Context) error) error {
	record, custody, err := m.readCustody(ctx, id)
	if err != nil {
		return err
	}
	if custody.Plan.Owner != owner || custody.Plan.Project != project {
		return fault.New(404, "not_found", "素材结果不存在")
	}
	// The original private nonce is verified against Source before any output is
	// promoted. This observes unknown facts only, without granting execution.
	if err = m.config.Delivery.RecordMedia(ctx, custody.Proof); err != nil {
		return err
	}
	if custody.Result == nil || custody.Status == "" || custody.Status == "unknown" || custody.Result.ExecutionUnconfirmed || custody.Result.RetainedArtifact != "" {
		return PreserveMediaUncertainty(fault.New(409, "media_execution_unconfirmed", "媒体进程或完整结果尚未确认，未重新执行"))
	}
	if err = fresh(ctx); err != nil {
		return err
	}
	files := map[string]*os.File{}
	defer func() {
		for _, file := range files {
			file.Close()
		}
	}()
	for variant, descriptor := range custody.Result.Variants {
		leaf := custody.Outputs[variant]
		if leaf == "" {
			return PreserveMediaUncertainty(mediaInvalid("媒体custody缺少对应输出叶子"))
		}
		file, err := m.temporary.Open(leaf, descriptor.ByteSize)
		if err != nil {
			return PreserveMediaUncertainty(err)
		}
		files[variant] = file
	}
	artifact, err := m.config.Artifacts.Preserve(ctx, custody.Plan, *custody.Result, files)
	if err != nil {
		return PreserveMediaUncertainty(err)
	}
	observation := MediaObservation{Status: custody.Status, Result: *custody.Result, Artifact: artifact}
	if custody.Status != "completed" {
		observation.Problem = "原媒体处理未完成，已保留观察结果"
	}
	if err = observation.Validate(custody.Plan); err != nil {
		return err
	}
	var envelope map[string]json.RawMessage
	if err = json.Unmarshal(custody.Proof, &envelope); err != nil {
		return err
	}
	encoded, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	envelope["observation"] = encoded
	raw, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	if _, err = m.config.Journal.Put(ctx, "media-"+id, raw, ""); err != nil {
		return PreserveMediaUncertainty(err)
	}
	if err = m.config.Delivery.RecordMedia(ctx, raw); err != nil {
		return err
	}
	if err = m.config.Delivery.DeliverMedia(ctx, raw, fresh); err != nil {
		return err
	}
	for variant, file := range files {
		expected := file
		_ = m.temporary.RemoveFile(ctx, custody.Outputs[variant], func(current *os.File) error {
			if current == nil {
				return nil
			}
			a, err := current.Stat()
			if err != nil {
				return err
			}
			b, err := expected.Stat()
			if err != nil {
				return err
			}
			if !os.SameFile(a, b) {
				return mediaInvalid("custody输出身份已变化")
			}
			return nil
		})
	}
	_ = m.config.Journal.RemoveKnown(ctx, "custody-"+id, record.SHA256)
	return nil
}
func isMissingMediaJournal(err error) bool { return errors.Is(err, os.ErrNotExist) }
