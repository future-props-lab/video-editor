package main

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"

// Unknown results remain available for inspection and keep the stop blocker.
// A corrupt journal/schema/I/O error alongside an unknown result must still
// fail startup; errors.As on a joined tree would accidentally hide it.
func onlyUnknownExportOutcomes(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !onlyUnknownExportOutcomes(child) {
				return false
			}
		}
		return true
	}
	if problem, ok := err.(*fault.Error); ok {
		return problem.Code == "render_outcome_unknown" && problem.Status == 409
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return onlyUnknownExportOutcomes(wrapped.Unwrap())
	}
	return false
}
