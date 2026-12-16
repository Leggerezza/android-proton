// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"errors"
)

// stageError tags an error with the connect stage that produced it. The stage
// is the stable short code used in logs, lastError and diagnostics so a
// failure can be attributed without reading the whole message.
type stageError struct {
	Stage string
	Err   error
}

func (e *stageError) Error() string { return e.Stage + ": " + e.Err.Error() }
func (e *stageError) Unwrap() error { return e.Err }

// stageErr wraps err with a stage code; nil stays nil.
func stageErr(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &stageError{Stage: stage, Err: err}
}

// failureCode reduces a connect error to a stable short code:
// servers, scan, cert, handshake, data, budget, or error.
func failureCode(err error) string {
	if err == nil {
		return ""
	}
	// A stage that already knows where it failed wins over the generic
	// deadline label: a data-probe timeout is a data failure, not the 90 s
	// attempt budget. "budget" is only for untagged deadline errors.
	var se *stageError
	if errors.As(err, &se) {
		return se.Stage
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "budget"
	}
	return "error"
}
