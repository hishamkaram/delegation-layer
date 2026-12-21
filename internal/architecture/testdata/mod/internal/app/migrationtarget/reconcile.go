// Package migrationtarget holds the registered classify exception.
package migrationtarget

import (
	"errors"

	"example.test/fixture/internal/task/prooferr"

	"example.test/fixture/internal/pueue"
)

// PendingError is a typed wrapper prooferr.Classify cannot express.
type PendingError struct{ Err error }

func (e *PendingError) Error() string { return e.Err.Error() }

// recordedTransitionPending keeps uncertainty unchanged and wraps the rest.
func recordedTransitionPending(err error) error {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return err
	}
	return &PendingError{Err: errors.Join(err, pueue.ErrBinding)}
}

// Pending exposes the exception to callers.
func Pending(err error) error { return recordedTransitionPending(err) }
