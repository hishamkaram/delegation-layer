package failure

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrRootIdentity is a root-owner fault, unlike uncertainty confined to one
// task. Continuing against a different root would violate the held lease.
var ErrRootIdentity = errors.New("scheduler state root identity changed")

// ErrTaskCleanupUnresolved marks a task invocation whose real cleanup owners
// remain in its error graph. The runtime must stop admission and join workers.
var ErrTaskCleanupUnresolved = errors.New("scheduler task cleanup unresolved")

var ErrAttemptPersistence = errors.New("scheduler admission diagnostic could not be persisted")

func CancellationOnly(err error) bool {
	return OnlyCauses(err, context.Canceled, context.DeadlineExceeded)
}

// Domain conflicts and cancellation can be wrapped or joined. A joined disk
// or invariant fault must never be mistaken for an expected race or shutdown.
func OnlyCauses(err error, allowed ...error) bool {
	if err == nil {
		return true
	}
	return prooferr.AllErrorCauses(err, func(leaf error) bool {
		for _, cause := range allowed {
			if errors.Is(leaf, cause) {
				return true
			}
		}
		return false
	})
}

// Unresolved reports a write that a later step, its readback or its retry, did
// not settle. A write that itself failed keeps that fault: the later error,
// often only the stop that ended both, must not hide it. A cancelled or
// conflicting write adds nothing, so the later error alone still describes it.
func Unresolved(writeErr, laterErr error) error {
	if OnlyCauses(writeErr, context.Canceled, context.DeadlineExceeded, contract.ErrConflict) {
		return laterErr
	}
	return errors.Join(writeErr, laterErr)
}

func StoreError(operation string, occurrence scheduleoccurrence.Occurrence, err error) error {
	return fmt.Errorf("scheduler %s schedule %s task %s: %w", operation, occurrence.ScheduleID, occurrence.TaskID, err)
}

// Root identity and retained cleanup owners affect the whole runtime. Other
// read faults remain confined to the occurrence whose evidence is unavailable.
func FatalResultReadError(err error) bool {
	return errors.Is(err, ErrRootIdentity) || errors.Is(err, ErrTaskCleanupUnresolved)
}
