package projectassets

import "context"

type MediaPending struct {
	TaskID, Status, Phase string
	Native                bool
}
type PreparedMediaRetry interface {
	Receipt() []byte
	Plan() MediaPlan
	Commit(context.Context, func(context.Context) error) (OwnedMedia, *MediaPending, error)
}
type MediaRetryRepository interface {
	MediaPending(context.Context, string, string, string) (*MediaPending, error)
	PrepareMediaRetry(context.Context, string, string, OriginalFact, func(context.Context) error) (PreparedMediaRetry, error)
	RecoverMediaRetry(context.Context, []byte) error
}
