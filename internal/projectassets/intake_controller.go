package projectassets

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type IntakeControllerConfig struct {
	Repository  IntakeRepository
	Retries     MediaRetryRepository
	Publication OriginalPublication
	Originals   OriginalReader
	Stager      OriginalPreparer
	Journal     *ProjectAssetJournal
	Media       *MediaManager
}
type intakeOperation struct {
	cancel      context.CancelFunc
	done        chan struct{}
	unconfirmed bool
}
type IntakeController struct {
	config     IntakeControllerConfig
	mu         sync.Mutex
	paused     bool
	recovering bool
	operations map[*intakeOperation]bool
}

func NewIntakeController(config IntakeControllerConfig) *IntakeController {
	return &IntakeController{config: config, operations: map[*intakeOperation]bool{}}
}
func (c *IntakeController) Ready() error {
	if c == nil || c.config.Repository == nil || c.config.Publication == nil || c.config.Originals == nil || c.config.Stager == nil || c.config.Journal == nil || c.config.Media == nil {
		return mediaUnavailable()
	}
	c.mu.Lock()
	paused := c.paused || c.recovering
	c.mu.Unlock()
	if paused {
		return fault.New(409, "video_asset_intakes_paused", "素材摄取已暂停")
	}
	return c.config.Media.Ready()
}
func (c *IntakeController) Upload(ctx context.Context, owner, project string, description contracts.OriginalDescription, source *os.File, fresh func(context.Context) error) ([]Original, error) {
	if err := description.Validate(); err != nil {
		return nil, err
	}
	if description.ByteSize > 200<<20 {
		return nil, fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	if !EditableFilename(description.Filename) {
		return nil, fault.New(422, "unsupported_file_type", "不支持此文件类型")
	}

	return c.create(ctx, owner, project, IntakeInput{Upload: &description}, source, fresh)
}
func (c *IntakeController) Copy(ctx context.Context, owner, project string, query CopyQuery, fresh func(context.Context) error) ([]Original, error) {
	canonical, err := CanonicalCopy(query.IDs)
	if err != nil {
		return nil, err
	}
	return c.create(ctx, owner, project, IntakeInput{Copy: &canonical}, nil, fresh)
}
func (c *IntakeController) create(requestCtx context.Context, owner, project string, input IntakeInput, upload *os.File, fresh func(context.Context) error) (originals []Original, problem error) {
	if err := c.Ready(); err != nil {
		return nil, err
	}
	if fresh == nil {
		return nil, fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	if err := fresh(requestCtx); err != nil {
		return nil, err
	}
	if err := requestCtx.Err(); err != nil {
		return nil, err
	}
	// Admission owns its lifetime after this point. Browser/plugin disconnection
	// never cancels a submitted original write or a registered media job.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(requestCtx), 3*time.Minute)
	op := &intakeOperation{cancel: cancel, done: make(chan struct{})}
	c.mu.Lock()
	if c.paused || c.recovering {
		c.mu.Unlock()
		cancel()
		return nil, fault.New(409, "video_asset_intakes_paused", "素材摄取已暂停")
	}
	c.operations[op] = true
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		op.unconfirmed = isIntakeUnconfirmed(problem)
		if !op.unconfirmed {
			delete(c.operations, op)
		}
		close(op.done)
		c.mu.Unlock()
	}()
	plan, handle, err := c.config.Repository.ReserveIntake(ctx, owner, project, input, fresh)
	if err != nil {
		return nil, err
	}
	scope, err := plan.Publication()
	if err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	journalSHA := ""
	record := func(observation IntakeObservation) error {
		raw, err := handle.Receipt(observation)
		if err != nil {
			return err
		}
		written, err := c.config.Journal.Put(ctx, "intake-"+plan.ID, raw, journalSHA)
		if err != nil {
			return err
		}
		journalSHA = written.SHA256
		return c.config.Repository.RecordIntake(ctx, raw)
	}
	if err = record(IntakeObservation{Phase: "reserved"}); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	if _, err = handle.Issue(ctx, fresh); err != nil {
		if isIntakeUnconfirmed(err) {
			return nil, err
		}
		return nil, c.reject(ctx, plan, handle, journalSHA, err)
	}
	if err = record(IntakeObservation{Phase: "staging"}); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	prior, err := c.config.Publication.Prior(ctx, scope)
	if err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	if prior != nil {
		return nil, PreserveMediaUncertainty(fault.New(409, "intake_request_reused", "新摄取编号已有原件回执，保留后核对"))
	}
	leases := []OriginalLease{}
	candidates := []Candidate{}
	facts := []OriginalFact{}
	knownNoCommit := true
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		for _, lease := range leases {
			if knownNoCommit {
				_ = lease.DiscardKnownRollback(cleanupCtx)
			}
			_ = lease.Close()
		}
	}()
	for index := range scope.ExpectedCount {
		description := contracts.OriginalDescription{}
		source := upload
		sourceID := ""
		closeSource := false
		if plan.Action == "copy" {
			sourceID = plan.Copy.IDs[index]
			source, description, err = c.copySource(ctx, owner, sourceID)
			closeSource = true
		} else {
			description = *plan.Upload
		}
		if err == nil {
			err = fresh(ctx)
		}
		var lease OriginalLease
		if err == nil {
			lease, err = c.config.Stager.Prepare(ctx, OriginalPreparation{Owner: owner, Project: project, RequestID: plan.ID, Description: description}, source)
		}
		if closeSource && source != nil {
			_ = source.Close()
		}
		if err != nil {
			return nil, c.reject(ctx, plan, handle, journalSHA, err)
		}
		leases = append(leases, lease)
		asset := lease.Record()
		canonical := description
		canonical.MIMEType = asset.MIMEType
		candidate := Candidate{Record: asset, Description: canonical}
		if err = ValidateCandidate(scope, candidate); err != nil {
			return nil, c.reject(ctx, plan, handle, journalSHA, err)
		}
		candidates = append(candidates, candidate)
		facts = append(facts, OriginalFact{Original: OriginalFrom(asset), Description: canonical, SourceID: sourceID})
	}
	if err = fresh(ctx); err != nil {
		return nil, c.reject(ctx, plan, handle, journalSHA, err)
	}
	if err = ctx.Err(); err != nil {
		return nil, c.reject(ctx, plan, handle, journalSHA, err)
	}
	observation := IntakeObservation{Phase: "publishing", Originals: facts}
	if err = record(observation); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	// A cancelled/failed call after entry can have a committed response. Only the
	// repository's positive rollback class permits original lease cleanup.
	knownNoCommit = false
	originals, created, err := c.config.Publication.Publish(ctx, scope, candidates)
	if err != nil {
		var rollback *PublicationRollback
		if errors.As(err, &rollback) {
			knownNoCommit = true
			return nil, c.reject(ctx, plan, handle, journalSHA, err)
		}
		return nil, PreserveMediaUncertainty(err)
	}
	expected := make([]Original, 0, len(facts))
	for _, fact := range facts {
		expected = append(expected, fact.Original)
	}
	if !created || !reflect.DeepEqual(originals, expected) {
		return nil, PreserveMediaUncertainty(mediaInvalid("新摄取的出版身份不符"))
	}
	for _, lease := range leases {
		if err = lease.Committed(ctx); err != nil {
			return nil, PreserveMediaUncertainty(err)
		}
	}
	observation.Phase = "published"
	if err = record(observation); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	registration, err := handle.RegisterPlan(ctx, observation)
	if err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	if _, err = c.config.Journal.Put(ctx, "registration-"+plan.ID, registration.Receipt(), ""); err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	handles, err := registration.Register(ctx, fresh)
	if err != nil {
		return nil, PreserveMediaUncertainty(err)
	}
	for _, media := range handles {
		if err = startMedia(ctx, c.config.Media, media, fresh); err != nil {
			raw, receiptErr := media.Receipt(MediaObservation{Status: "cancelled", Result: MediaResult{Variants: map[string]DerivedFile{}}, Problem: "素材处理未开始，原件已保留"})
			if receiptErr != nil {
				return nil, PreserveMediaUncertainty(receiptErr)
			}
			mediaPlan, planErr := media.Plan()
			if planErr != nil {
				return nil, PreserveMediaUncertainty(planErr)
			}
			if _, receiptErr = c.config.Journal.Put(ctx, "media-"+mediaPlan.ID, raw, ""); receiptErr != nil {
				return nil, PreserveMediaUncertainty(receiptErr)
			}
			if receiptErr = media.RejectUnissued(ctx, raw); receiptErr != nil {
				return nil, PreserveMediaUncertainty(receiptErr)
			}
		}
	}
	return originals, nil
}
func (c *IntakeController) reject(_ context.Context, plan IntakePlan, handle LiveIntake, previous string, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := handle.Receipt(IntakeObservation{Phase: "rejected", Problem: "原件出版前请求已拒绝，未重新执行"})
	if err != nil {
		return PreserveMediaUncertainty(err)
	}
	if _, err = c.config.Journal.Put(ctx, "intake-"+plan.ID, raw, previous); err != nil {
		return PreserveMediaUncertainty(err)
	}
	if err = handle.RejectUnpublished(ctx, raw); err != nil {
		return PreserveMediaUncertainty(err)
	}
	return cause
}
func isIntakeUnconfirmed(err error) bool {
	var unknown *IntakeIssueUnknown
	return MediaUnconfirmed(err) || errors.As(err, &unknown)
}
