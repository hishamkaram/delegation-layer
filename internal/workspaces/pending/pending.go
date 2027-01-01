// Package pending classifies retryable operation and lease contention without dropping cleanup causes.
package pending

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// AdmissionCleanup identifies an unresolved workspace admission independently
// of the coordinator's private handles, including projected cleanup errors.
type AdmissionCleanup interface {
	error
	WorkspaceAdmissionCleanup()
}

func PendingError(err error) bool {
	var lifetimeCleanup *taskdir.LifetimeOwnerCleanupError
	var admissionCleanup AdmissionCleanup
	if errors.As(err, &lifetimeCleanup) || errors.As(err, &admissionCleanup) {
		return false
	}
	if !errors.Is(err, workspace.ErrPending) && !prooferr.DecisionIs(err, workspace.ErrBusy) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, workspace.ErrPending) || errors.Is(cause, workspace.ErrBusy) ||
			errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, task.ErrLockBusy) ||
			errors.Is(cause, queueprotocol.ErrInFlight) || errors.Is(cause, pueue.ErrSubmissionUncertain) || errors.Is(cause, pueue.ErrEnqueueUncertain)
	})
}

// PendingAtDeadline adds pending identity only when this observer's own
// deadline passed and the operation reports a deadline itself, or a supervisor
// that was still starting when its own wait ended.
func PendingAtDeadline(ctx context.Context, err error) error {
	outOfTime := errors.Is(err, context.DeadlineExceeded) || startcontention.Only(err)
	if PendingError(err) || !errors.Is(ctx.Err(), context.DeadlineExceeded) || !outOfTime {
		return err
	}
	pending := errors.Join(workspace.ErrPending, err)
	if PendingError(pending) {
		return pending
	}
	return err
}

// UseOwnerContended reports a lease refusal whose every cause is another
// live owner; a joined concrete fault is not contention.
func UseOwnerContended(err error) bool {
	var cleanup *taskdir.LifetimeOwnerCleanupError
	if errors.As(err, &cleanup) {
		return false
	}
	return lockcontention.Only(err)
}
