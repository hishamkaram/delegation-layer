package supervisor

import (
	"context"
	"errors"
	"time"
)

// maxMaintenanceReplyReserve bounds the time a maintenance observation leaves
// to its caller before the caller's own deadline. The caller needs it to close
// clients, release locks, deliver a reply and verify records; a scan that ran
// to the hard deadline would leave that reply undeliverable.
const maxMaintenanceReplyReserve = 5 * time.Second

// maintenanceObservationContext ends a maintenance observation early enough
// for its caller to report it: the reserve is a fifth of the remaining time,
// at most maxMaintenanceReplyReserve. A context without a deadline is kept.
func maintenanceObservationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	reserve := min(maxMaintenanceReplyReserve, time.Until(deadline)/5)
	return context.WithDeadline(ctx, deadline.Add(-max(reserve, 0)))
}

// MaintenanceInterruptedError marks a maintenance observation that its own
// deadline or cancellation stopped before it reached a decision. Only the
// maintenance owners in this package create it, after the whole-error
// classification, so a bare deadline from any other step is never mistaken
// for it. It blames no resource and grants no authority.
type MaintenanceInterruptedError struct {
	Reason string
	Cause  error
}

func (e *MaintenanceInterruptedError) Error() string {
	return "private supervisor maintenance observation was interrupted: " + e.Cause.Error()
}

func (e *MaintenanceInterruptedError) Unwrap() error { return e.Cause }

// markMaintenanceInterruption types err when observation ended and every
// cause is interruption, busy or a recognized migration wrapper.
func markMaintenanceInterruption(observation context.Context, err error) error {
	if err == nil || observation.Err() == nil {
		return err
	}
	reason, interrupted := MaintenanceInterruption(err)
	if !interrupted {
		return err
	}
	var marked *MaintenanceInterruptedError
	if errors.As(err, &marked) {
		return err
	}
	return &MaintenanceInterruptedError{Reason: reason, Cause: err}
}

// MaintenanceObservationInterrupted reports the reason when the entire error
// is a marked maintenance interruption, optionally under recognized migration
// wrappers. A joined fault from any other step defeats it.
func MaintenanceObservationInterrupted(err error) (string, bool) {
	var marked *MaintenanceInterruptedError
	if !errors.As(err, &marked) {
		return "", false
	}
	reason, interrupted := MaintenanceInterruption(err)
	if !interrupted || reason != marked.Reason {
		return "", false
	}
	return reason, true
}
