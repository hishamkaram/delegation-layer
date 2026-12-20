package cancelresult

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Route determines what a cancellation may report after a stop attempt.
type Route uint8

const (
	NoSnapshot Route = iota
	TerminalRace
	StoredOnly
	WithOutcome
)

// Decide preserves every independent failure, acknowledging only a clean duplicate.
func Decide(stopErr error) (Route, error) {
	if prooferr.AllErrorCauses(stopErr, func(cause error) bool { return prooferr.DecisionIs(cause, taskretirement.ErrTaskPruned) }) {
		// Retention retired the task under the stop writer; its records are
		// gone, so further reads would only add absence to the classification.
		return NoSnapshot, stopErr
	}
	if prooferr.DecisionIs(stopErr, task.ErrTerminalTask) {
		return TerminalRace, stopErr
	}
	// A stop that could not prove what it read or wrote reports nothing
	// beside its uncertainty, including a winner that appeared meanwhile.
	if errors.Is(stopErr, prooferr.ErrUncertainDurability) {
		return NoSnapshot, stopErr
	}
	if prooferr.DecisionIs(stopErr, task.ErrStopAlreadyRequested) {
		if duplicateCancellationOnly(stopErr) {
			stopErr = nil
		}
		return StoredOnly, stopErr
	}
	return WithOutcome, stopErr
}

// TerminalOnly reports whether another inspection can resolve the entire failure.
func TerminalOnly(stopErr error) bool {
	return !taskdir.CleanupFault(stopErr) && prooferr.AllErrorCauses(stopErr, func(cause error) bool { return prooferr.DecisionIs(cause, task.ErrTerminalTask) })
}

// A duplicate intent is an idempotent acknowledgment only when no independent
// storage, durability, or cleanup fault accompanies it.
func duplicateCancellationOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.DecisionIs(cause, task.ErrStopAlreadyRequested) })
}
