package retirementobservation

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closureobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// PendingClosure maps a busy or absent task exclusion to a refusal.
// Cleanup faults and every other error stay errors.
func PendingClosure(err error, cleanup bool) (retention.Closure, bool) {
	if err == nil || cleanup {
		return retention.ClosureUnknown, false
	}
	busy := func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) }
	var pending *closureobservation.PendingError
	if errors.As(err, &pending) && prooferr.AllErrorCauses(err, func(cause error) bool { return busy(cause) || task.RecordAbsent(cause) }) {
		if pending.Reason() == executionclosure.ConnectorClosureOwnerBusy {
			return retention.ClosureOwnerBusy, true
		}
		return retention.ClosureUnproven, true
	}
	if lockcontention.Only(err) {
		return retention.ClosureOwnerBusy, true
	}
	return retention.ClosureUnknown, false
}

// A refusal describes evidence that could be read. A failed observation
// instead reaches the prune caller as a fault or interruption.
func Failed(err error) bool {
	return prooferr.ContextInterruptionOnly(err) || recordfault.IOFailed(err)
}

func InvalidPublication(err error) (retention.Publication, time.Time, error) {
	if Failed(err) {
		return retention.PublicationUnknown, time.Time{}, err
	}
	return retention.PublicationInvalid, time.Time{}, nil
}

func MismatchedRelease(err error) (retention.Session, error) {
	if Failed(err) {
		return retention.SessionUnknown, err
	}
	return retention.SessionReleaseMismatch, nil
}

func Busy(err error, cleanup bool) bool {
	return err != nil && !cleanup && lockcontention.Only(err)
}

func Published(outcome string) (retention.Publication, taskretirement.TaskRetirementPublication, bool) {
	publication, verdict := retention.PublicationCommitted, taskretirement.TaskRetirementCommitted
	switch outcome {
	case task.VerdictCommitted:
	case task.VerdictRejected:
		publication, verdict = retention.PublicationRejected, taskretirement.TaskRetirementRejected
	default:
		return retention.PublicationInvalid, "", false
	}
	return publication, verdict, true
}
