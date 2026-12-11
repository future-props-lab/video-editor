package exporting

import (
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// EngineOutcomeUnknown retains local evidence/worker ownership uncertainty.
// Even a wrapped cancellation cannot turn this into a confirmed terminal task.
type EngineOutcomeUnknown struct{ cause error }

func (*EngineOutcomeUnknown) Error() string {
	return "本地导出观察或进程回收未确认；原件与任务保留供核对"
}
func (e *EngineOutcomeUnknown) Unwrap() error { return e.cause }

func PreserveEngineUncertainty(cause error) error {
	return &EngineOutcomeUnknown{cause: cause}
}
func engineUnconfirmed(err error) bool {
	var unconfirmed *EngineOutcomeUnknown
	return errors.As(err, &unconfirmed) || errors.Is(err, process.ErrDuplexCleanup)
}
