package exporting

import (
	"context"
	"encoding/json"
	"os"
)

// Observation is private recovery evidence, not an alternative public task.
// Unknown outcomes retain the original task state. A published identity is
// accepted only after the application's publication receipt confirms it.
type Observation struct {
	Handoff   *SegmentHandoffReceipt `json:"handoff,omitempty"`
	Segments  []PublishedSegment     `json:"segments,omitempty"`
	Cache     bool                   `json:"cache,omitempty"`
	Phase     string                 `json:"phase"`
	Output    Output                 `json:"output"`
	Published *PublishedFile         `json:"published,omitempty"`
	Problem   string                 `json:"problem,omitempty"`
}

func (o Observation) Validate() error {
	if o.Handoff != nil && (o.Phase != "completed" || len(o.Segments) == 0 || o.Handoff.State != "published" || len(o.Handoff.Nodes) != len(o.Segments) || len(o.Handoff.Assets) != len(o.Segments)) {
		return invalid("分段画布回执不完整")
	}
	switch o.Phase {
	case "admitted", "issued", "rendered", "publishing", "completed", "failed", "cancelled", "unknown":
	default:
		return invalid("导出观察阶段无效")
	}
	if len(o.Problem) > 512 {
		return invalid("导出观察说明过长")
	}
	if o.Output.ByteSize < 0 || (o.Output.ByteSize > 0 && !digestPattern.MatchString(o.Output.SHA256)) {
		return invalid("导出观察原件摘要无效")
	}
	if o.Published != nil && o.Phase != "completed" {
		return invalid("未完成的导出不能声明已发布结果")
	}
	if o.Published != nil && (o.Output.Partial || o.Output.Truncated || o.Output.ByteSize <= 0 || o.Published.ID == "" || o.Published.ByteSize != o.Output.ByteSize) {
		return invalid("导出观察发布记录无效")
	}
	if len(o.Segments) > 0 {
		if o.Phase != "completed" || o.Published != nil || o.Cache || o.Output.Partial || o.Output.Truncated || o.Output.ByteSize <= 0 || len(o.Segments) > 100 {
			return invalid("分段完成回执无效")
		}
		for _, s := range o.Segments {
			if s.Asset.ID == "" || s.Asset.ByteSize <= 0 || !digestPattern.MatchString(s.SHA) || !json.Valid(s.Probe) {
				return invalid("分段完成原件无效")
			}
		}
	}
	var probe map[string]json.RawMessage
	if o.Phase == "completed" && (o.Published == nil && !o.Cache && len(o.Segments) == 0 || o.Cache && (o.Published != nil || o.Output.Partial || o.Output.Truncated || o.Output.ByteSize <= 0) || json.Unmarshal(o.Output.Probe, &probe) != nil || len(probe) == 0) {
		return invalid("成片完成需要已确认的原件与发布回执")
	}
	return nil
}

type OwnedExport interface {
	Issue(context.Context, func(context.Context) error) (Request, error)
	Check(context.Context, func(context.Context) error) error
	Receipt(Observation) ([]byte, error)
}
type ControllerRepository interface {
	AdmitOwnedExport(context.Context, string, string, CreateInput, func(context.Context) error) (Task, OwnedExport, error)
	ExportTask(context.Context, string, string, string) (Task, error)
	ObserveExport(context.Context, []byte) error
	ReconcileExportObservation(context.Context, []byte, PublicationRepository) ([]byte, error)
	SettleObservedExport(context.Context, []byte, PublicationRepository) (Task, error)
	RequestExportCancel(context.Context, string, string, string, func(context.Context) error) (Task, error)
}
type Renderer interface {
	Render(context.Context, string, string, Request, *os.File) (Output, error)
}

// IssueOutcomeUnknown preserves an ambiguous source COMMIT even when its cause
// is context cancellation. A cancelled transport is not a cancellation receipt.
type IssueOutcomeUnknown struct{ Cause error }

func (e *IssueOutcomeUnknown) Error() string {
	return "导出领取提交结果未确认: " + e.Cause.Error()
}
func (e *IssueOutcomeUnknown) Unwrap() error { return e.Cause }
