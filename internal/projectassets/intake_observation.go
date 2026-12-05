package projectassets

import (
	"encoding/json"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

type OriginalFact struct {
	Original    Original                      `json:"original"`
	Description contracts.OriginalDescription `json:"description"`
	SourceID    string                        `json:"source_id,omitempty"`
}
type IntakeObservation struct {
	Phase     string         `json:"phase"`
	Originals []OriginalFact `json:"originals,omitempty"`
	Problem   string         `json:"problem,omitempty"`
}

func (o IntakeObservation) Validate(plan IntakePlan) error {
	scope, err := plan.Publication()
	if err != nil {
		return err
	}
	switch o.Phase {
	case "reserved", "staging", "publishing", "published", "registered", "rejected", "unknown":
	default:
		return invalidIntake()
	}
	if len(o.Problem) > 512 {
		return invalidIntake()
	}
	if len(o.Originals) == 0 {
		if o.Phase == "publishing" || o.Phase == "published" || o.Phase == "registered" {
			return invalidIntake()
		}
		return nil
	}
	if len(o.Originals) != scope.ExpectedCount {
		return invalidIntake()
	}
	originals := make([]Original, 0, len(o.Originals))
	for index, fact := range o.Originals {
		if err = fact.Description.Validate(); err != nil {
			return err
		}
		d, a := fact.Description, fact.Original
		if a.OriginalFilename != d.Filename || a.MIME != d.MIMEType || a.ByteSize != d.ByteSize {
			return invalidIntake()
		}
		if plan.Action == "copy" {
			if fact.SourceID != plan.Copy.IDs[index] {
				return invalidIntake()
			}
		} else {
			if fact.SourceID != "" || d.Filename != plan.Upload.Filename || d.ByteSize != plan.Upload.ByteSize || d.ContentSHA256 != plan.Upload.ContentSHA256 {
				return invalidIntake()
			}
		}
		originals = append(originals, a)
	}
	raw, err := json.Marshal(originals)
	if err != nil {
		return err
	}
	_, err = ParseOriginals(raw, scope.ExpectedCount)
	return err
}
