package main

import (
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"testing"
)

func TestExportUnknownRecoveryDoesNotHideCorruptEvidence(t *testing.T) {
	unknown := fault.New(409, "render_outcome_unknown", "retained")
	for _, err := range []error{unknown, fmt.Errorf("recovery: %w", unknown), errors.Join(unknown, unknown)} {
		if !onlyUnknownExportOutcomes(err) {
			t.Fatal("unknown-only result made retained tasks unreadable", err)
		}
	}
	for _, err := range []error{nil, errors.New("corrupt"), errors.Join(unknown, errors.New("corrupt")), fault.New(409, "render_binding_conflict", "mismatch")} {
		if onlyUnknownExportOutcomes(err) {
			t.Fatal("unknown result hid another failure", err)
		}
	}
}
