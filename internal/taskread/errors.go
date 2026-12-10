package taskread

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

type Code string

const (
	InvalidRequest            Code = "invalid_request"
	RootMismatch              Code = "root_mismatch"
	TaskNotFound              Code = "task_not_found"
	TaskPruned                Code = "task_pruned"
	EvidenceInvalid           Code = "task_evidence_invalid"
	SupervisorUnavailable     Code = "supervisor_unavailable"
	ObservationTimeout        Code = "supervisor_observation_timeout"
	ControlBusy               Code = "control_busy"
	UnsupportedFeature        Code = "unsupported_feature"
	InteractionUnavailable    Code = "interaction_unavailable"
	InteractionConflict       Code = "interaction_conflict"
	InteractionClosed         Code = "interaction_closed"
	InteractionRequestInvalid Code = "interaction_request_invalid"
	LogObjectReplaced         Code = "log_object_replaced"
	LogTruncated              Code = "log_truncated"
	InvalidCursor             Code = "invalid_cursor"
	ResultUnavailable         Code = "result_unavailable"
	Cancelled                 Code = "cancelled"
	ObservationFailed         Code = "observation_failed"
)

// Error keeps the actionable public category and the original local cause.
// Unknown faults never acquire retry permission through string matching.
type Error struct {
	ReasonCode string `json:"reason_code,omitempty"`
	Code       Code   `json:"code"`
	Stage      string `json:"stage"`
	NextAction string `json:"next_action"`
	cause      error
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Stage }
func (e *Error) Unwrap() error { return e.cause }

func Failure(code Code, stage string, cause error) *Error {
	return &Error{Code: code, Stage: stage, NextAction: "stop_and_report", cause: cause}
}

func Classify(stage string, err error) *Error {
	if known := typedReadFailure(err); known != nil {
		return known
	}
	if taskPrunedOnly(err) {
		// Retention consumed the ID and removed its records; nothing retries.
		result := Failure(TaskPruned, stage, err)
		result.NextAction = "none"
		return result
	}
	code := classifyControlFault(stage, err)
	result := Failure(code, stage, err)
	if code == ControlBusy || code == ObservationTimeout || (code == ObservationFailed && task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, pueue.ErrStatusTransient) })) {
		result.NextAction = "retry_later"
	}
	return result
}

func classifyReadFault(stage string, err error) Code {
	switch {
	case errors.Is(err, task.ErrInteractionUnavailable):
		return InteractionUnavailable
	case errors.Is(err, task.ErrInteractionConflict):
		return InteractionConflict
	case errors.Is(err, task.ErrInteractionClosed):
		return InteractionClosed
	case errors.Is(err, task.ErrInteractionRequest):
		return InteractionRequestInvalid
	case errors.Is(err, taskdir.ErrLogObjectReplaced):
		return LogObjectReplaced
	case errors.Is(err, taskdir.ErrLogTruncated):
		return LogTruncated
	case errors.Is(err, taskdir.ErrLogCursor):
		return InvalidCursor
	case errors.Is(err, tasklifecycle.ErrCurrentSupervisorUnavailable):
		return SupervisorUnavailable
	case errors.Is(err, task.ErrIdentityMismatch):
		return EvidenceInvalid
	case errors.Is(err, os.ErrNotExist) && stage == "task":
		return TaskNotFound
	case stage == "evidence":
		return EvidenceInvalid
	default:
		return ObservationFailed
	}
}

func typedReadFailure(err error) *Error {
	if taskdir.CleanupFault(err) {
		return nil
	}
	var known *Error
	if errors.As(err, &known) && task.AllErrorCauses(err, func(cause error) bool { return errors.Is(known, cause) }) {
		copy := *known
		copy.cause = err
		return &copy
	}
	return nil
}

func classifyControlFault(stage string, err error) Code {
	switch {
	case taskdir.CleanupFault(err):
		return ObservationFailed
	case errors.Is(err, task.ErrEvidenceFault), errors.Is(err, task.ErrInvariantFault):
		return EvidenceInvalid
	case task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, context.Canceled) }):
		return Cancelled
	case pureObservationTimeout(err):
		return ObservationTimeout
	case errors.Is(err, task.ErrUnsupportedSchema), errors.Is(err, taskdir.ErrConnectorDisabled):
		return UnsupportedFeature
	case stage == "guard" && errors.Is(err, task.ErrIdentityMismatch):
		return RootMismatch
	case task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) }):
		return ControlBusy
	default:
		return classifyReadFault(stage, err)

	}
}

// taskPrunedOnly admits only a retired-task error. A pruned marker joined to
// any other fault keeps that fault's classification.
func taskPrunedOnly(err error) bool {
	return task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrTaskPruned) })
}

func pureObservationTimeout(err error) bool {
	deadline := errors.Is(err, context.DeadlineExceeded)
	return task.AllErrorCauses(err, func(cause error) bool {
		// A queue's unknown marker is compatible with a timeout only when the
		// observation actually reached its deadline. Other faults stay faults.
		return errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, pueue.ErrInFlight) || (deadline && errors.Is(cause, pueue.ErrUnknown))
	})
}
