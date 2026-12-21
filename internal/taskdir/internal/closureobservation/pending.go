package closureobservation

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
)

type PendingError struct {
	reason executionclosure.ConnectorClosurePendingReason
	cause  error
}

func (e *PendingError) Error() string { return e.cause.Error() }
func (e *PendingError) Unwrap() error { return e.cause }
func Classify(err error, missing executionclosure.ConnectorClosurePendingReason, cleanup bool) error {
	if err == nil || cleanup {
		return err
	}
	if lockcontention.Only(err) {
		return &PendingError{reason: executionclosure.ConnectorClosureOwnerBusy, cause: err}
	}
	if task.RecordAbsent(err) {
		return &PendingError{reason: missing, cause: err}
	}
	return err
}

func (e *PendingError) Reason() executionclosure.ConnectorClosurePendingReason { return e.reason }

func Observe(proof *executionclosure.ConnectorExecutionClosure, err error, cleanup bool) (executionclosure.ConnectorExecutionClosureObservation, error) {
	if cleanup {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	var pending *PendingError
	if errors.As(err, &pending) && prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, os.ErrNotExist) }) {
		return executionclosure.ConnectorExecutionClosureObservation{PendingReason: pending.reason}, nil
	}
	if err != nil {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	if proof == nil {
		return executionclosure.ConnectorExecutionClosureObservation{PendingReason: executionclosure.ConnectorClosureUnproven}, nil
	}
	return executionclosure.ConnectorExecutionClosureObservation{Proof: proof}, nil
}
