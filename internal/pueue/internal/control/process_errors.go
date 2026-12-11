package control

import (
	"context"
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
)

func statusObservationError(err error) error {
	if err == nil || transport.PendingFrom(err) != nil {
		return err
	}
	classified := errors.Join(ErrStatusOperational, err)
	if transientStatusCommandError(err) {
		classified = errors.Join(classified, ErrStatusTransient)
	}
	return classified
}

func transientStatusCommandError(err error) bool {
	if err == nil || errors.Is(err, ErrControlLimit) {
		return false
	}
	return completedExit(err) || errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ENOMEM)
}

func completedExit(err error) bool {
	var exited interface {
		ExitCode() int
		Exited() bool
	}
	return errors.As(err, &exited) && exited.Exited()
}

// statusCommandError attributes one status command's observation error. A
// command that never started is no observation: when the caller's own ended
// context is its only cause, that interruption is returned unchanged, as the
// in-process path does. A started command, a live caller, a pending handle or
// any independent preparation or cleanup fault keeps status attribution.
func statusCommandError(ctx context.Context, result CommandResult, err error) error {
	if !result.Started && callerInterruption(ctx, err) {
		return err
	}
	return statusObservationError(err)
}
