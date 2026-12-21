package pueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/versionprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// pendingSnapshotError is the unknown-queue observation produced when a status
// command is still in flight. It exposes the same leaves as
// errors.Join(ErrUnknown, cause), so existing classifiers are unchanged, and
// records that this ErrUnknown exists only because of that pending command.
// Only ReconcileCallerInterruption may retire it, and only after proving the
// command settled cleanly.
type pendingSnapshotError struct{ cause error }

func (e *pendingSnapshotError) Error() string {
	return errors.Join(protocol.ErrUnknown, e.cause).Error()
}

func (e *pendingSnapshotError) Unwrap() []error { return []error{protocol.ErrUnknown, e.cause} }

// ReconcileCallerInterruption decides, after the owning client has closed and
// every pending command has settled, whether err records only that the
// caller's own context ended while supervisor probes were running.
//
// It returns the caller's pure context error only when ctx has ended and every
// node of err is a join, a pending snapshot wrapper, a caller-detached
// InFlightError whose settled command passed its existing validator, or a bare
// context cancellation or deadline. Any other node, an unknown or timeout
// detach, an unsettled or failed command, or a failed validation keeps err.
// A command's own failure is already reported by its pending owner. Output
// that only the validator rejects is new evidence, so it is joined to err.
// Pending ownership stays in err, so lock and cleanup owners are unaffected.
func ReconcileCallerInterruption(ctx context.Context, err error) error {
	if err == nil || ctx == nil || ctx.Err() == nil {
		return err
	}
	walk := settledInterruptionWalk{validated: make(map[*Pending]bool)}
	clean := walk.visit(err) && walk.inFlight > 0
	if walk.validationErr != nil {
		return errors.Join(err, walk.validationErr)
	}
	if !clean {
		return err
	}
	if walk.canceled {
		return context.Canceled
	}
	return context.DeadlineExceeded
}

type settledInterruptionWalk struct {
	validated     map[*Pending]bool
	validationErr error
	inFlight      int
	canceled      bool
}

// visit reports whether node may be part of a clean caller interruption. It
// recurses only through node types whose meaning it owns; arbitrary
// single-unwrap wrappers are concrete faults and are rejected.
func (w *settledInterruptionWalk) visit(node error) bool {
	// Exact node matching is the contract: errors.As or errors.Is would
	// look through arbitrary wrappers that may carry a concrete fault.
	switch typed := node.(type) { //nolint:errorlint // exact node identity; wrappers are deliberately rejected
	case *InFlightError:
		return w.visitInFlight(typed)
	case *pendingSnapshotError:
		inFlight, ok := typed.cause.(*InFlightError) //nolint:errorlint // exact cause this wrapper was built from
		if !ok || inFlight == nil || inFlight.Pending == nil {
			return false
		}
		if _, _, status := inFlight.Pending.StatusIdentity(); !status {
			return false
		}
		return w.visitInFlight(inFlight)
	case interface{ Unwrap() []error }:
		children := typed.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !w.visit(child) {
				return false
			}
		}
		return true
	}
	return w.visitContextLeaf(node)
}

// visitContextLeaf accepts only the exact context sentinels. A wrapped
// context error is a different node and may carry a concrete fault.
func (w *settledInterruptionWalk) visitContextLeaf(leaf error) bool {
	if leaf == context.Canceled { //nolint:errorlint // exact leaf identity
		w.canceled = true
		return true
	}
	return leaf == context.DeadlineExceeded //nolint:errorlint // exact leaf identity
}

// visitInFlight checks the detach reason of every observation node, while
// validating each command's settled result once.
func (w *settledInterruptionWalk) visitInFlight(inFlight *InFlightError) bool {
	if inFlight == nil || inFlight.Pending == nil || inFlight.DetachReason() != transport.DetachCaller {
		return false
	}
	// Transport stores the caller context's own Err, never a wrapper.
	if !w.visitContextLeaf(inFlight.CallerCause()) {
		return false
	}
	w.inFlight++
	pending := inFlight.Pending
	if valid, seen := w.validated[pending]; seen {
		return valid
	}
	result, done := pending.Result()
	if !done {
		w.validated[pending] = false
		return false
	}
	valid := false
	if result.Err == nil && result.Started && result.ExitCode == 0 {
		qualified, validationErr := settledProbeValidation(pending, result)
		if validationErr != nil {
			w.validationErr = errors.Join(w.validationErr, validationErr)
		}
		valid = qualified && validationErr == nil
	}
	w.validated[pending] = valid
	return valid
}

// settledProbeValidation applies the validator the observation would have
// applied had it waited for a successful command. Only the read-only probes
// used for runtime observation qualify; any other command cannot prove a
// clean interruption.
func settledProbeValidation(pending *Pending, result CommandResult) (qualified bool, err error) {
	if pending.VersionProbe() {
		_, err = versionprobe.Validate(result)
		return true, err
	}
	if _, version, ok := pending.StatusIdentity(); ok {
		_, err = commandstatus.Snapshot(result, version)
		return true, err
	}
	return false, nil
}
