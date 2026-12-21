package inspectionpoll

import (
	"errors"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func shouldStop(err error) bool {
	return prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) || supervisorstaged.PendingInspectionCommand(err) != nil
}

// Classify applies to watchdog and terminal-event observations. A valid
// no-match and a transient control failure remain retryable only within the
// caller's immutable observation deadline. The latter retains its cause so a
// persistent control failure is reported at that deadline. Pending commands,
// identity faults, evidence faults, and other policy failures stop immediately.
func Classify(observation queueobservation.InspectionObservation, err error) (retry bool, resultErr error) {
	if err == nil {
		return false, nil
	}
	// A failed proof is never retried as a transient status: the caller's
	// retry repeats the proof.
	if shouldStop(err) || errors.Is(err, prooferr.ErrUncertainDurability) {
		return false, err
	}
	if prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || prooferr.DecisionIs(err, task.ErrEvidenceFault) ||
		prooferr.DecisionIs(err, queueprotocol.ErrBinding) || prooferr.DecisionIs(err, queueprotocol.ErrConfiguration) {
		return false, err
	}
	if observation.Pending == nil && commandstatus.TransientOnly(err) {
		return true, &retryableStatusError{cause: err}
	}
	if observation.Pending == nil && prooferr.AllErrorCauses(err, func(candidate error) bool {
		return errors.Is(candidate, queueprotocol.ErrUnknown)
	}) {
		return true, nil
	}
	return false, err
}

// retryableStatusError preserves a completed but unusable control
// observation while the immutable admission clock still permits another exact
// read. Identity, evidence, and deadline failures never use this wrapper.
type retryableStatusError struct {
	cause error
}

func (err *retryableStatusError) Error() string {
	return err.cause.Error()
}

func (err *retryableStatusError) Unwrap() error {
	return err.cause
}

// RetryCause returns the retained transient status failure, if any.
func RetryCause(err error) error {
	var retry *retryableStatusError
	if !errors.As(err, &retry) || retry == nil {
		return nil
	}
	return retry.cause
}
