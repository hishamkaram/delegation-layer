package recovery

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// OwnerLost is the reason code of a task whose guardian is gone, where only
// that guardian could prove that the task's processes ended.
const OwnerLost = "task_guardian_lost"

// ownerLostError marks the unverifiable state of a cooperative scope without
// its guardian. The same identity in another scope means something else.
type ownerLostError struct{ cause error }

func (e *ownerLostError) Error() string { return e.cause.Error() }
func (e *ownerLostError) Unwrap() error { return e.cause }

// ownerLost marks a cooperative recovery that met nothing but the missing owner.
func ownerLost(err error) error {
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, scopeerr.ErrUnverifiableLaunch) }) {
		return err
	}
	return &ownerLostError{cause: err}
}

// nameOwnerLoss gives the loss its public code when it is the whole error.
func nameOwnerLoss(id string, err error) error {
	var lost *ownerLostError
	if !errors.As(err, &lost) || !prooferr.Explains(lost, err) {
		return err
	}
	return &controlfact.ControlFactError{
		ResourceKind: "task", ResourceID: id, FactKind: "lifetime", Name: "guardian", ReasonCode: OwnerLost, NextAction: "stop_and_report",
		Message: "The Delegate process that watched task " + id + " is gone, and it did not record how the task ended. Until this computer restarts, Delegate cannot prove that the task's processes ended, so it does not report an end. Check the task's working directory and running processes yourself. After the next restart, run this command again.",
		Cause:   err,
	}
}
