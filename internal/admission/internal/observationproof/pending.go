package observationproof

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// When a local read replaces an observation failure, keep the exact
// unfinished command and its detach metadata for CloseAfterPending. The
// replaced observation's verdict, including expiry, has no such authority.
func RetainPending(readErr, observed error) error {
	var command *pueue.InFlightError
	if readErr == nil || !errors.As(observed, &command) || command == nil || command.Pending == nil {
		return readErr
	}
	select {
	case <-command.Pending.Done():
		return readErr
	default:
		return prooferr.JoinOutcome(command, readErr)
	}
}

// uncertainObservationError is an observation's error with any command the
// observation left pending owned by it, so a failed proof returned in place
// of the local reread keeps that command's owner.
func WithPending(err error, pending *pueue.Pending) error {
	if pending != nil && supervisorstaged.PendingInspectionCommand(err) == nil {
		return prooferr.JoinOutcome(err, &pueue.InFlightError{Pending: pending})
	}
	return err
}
