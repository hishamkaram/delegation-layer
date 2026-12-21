package journalfault

import (
	"errors"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A journal wait can expire while acquiring a lock. Only the wait itself may
// be retried or treated as inconclusive. A failed unlock can share the same
// error tree, even when no typed cleanup owner is present.
func WaitOnly(err error) bool {
	return !errors.Is(err, prooferr.ErrUncertainDurability) && !taskdir.CleanupFault(err) &&
		prooferr.AllErrorCauses(err, func(cause error) bool {
			return prooferr.ContextInterruptionOnly(cause) || errors.Is(cause, task.ErrLockBusy)
		})
}

// A supervisor failure and a local read failure can have the very same
// cause. Mark the latter at its origin so a successful reread cannot erase
// it. A plain admission expiry is a decision and a pure wait is retryable.
type inspectionJournalReadError struct{ error }

func (e *inspectionJournalReadError) Unwrap() error { return e.error }

func MarkRead(err error) error {
	if err == nil || WaitOnly(err) || prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, inspectioncontract.ErrAdmissionExpired)
	}) {
		return err
	}
	return &inspectionJournalReadError{err}
}

func ReadFault(err error) bool {
	var journal *inspectionJournalReadError
	return errors.As(err, &journal) || errors.Is(err, prooferr.ErrUncertainDurability) || taskdir.CleanupFault(err)
}
