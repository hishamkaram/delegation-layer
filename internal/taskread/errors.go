package taskread

import (
	"context"
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/askedquestion"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
	taskcurrentqueue "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"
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

// RequestAlreadyAnswered is the reason code of a reply that lost to another.
const RequestAlreadyAnswered = "request_already_answered"

// OptionValuesNotShown is the reason code of a reply to a question whose option
// values this caller did not receive. The question can be answered elsewhere.
const OptionValuesNotShown = "option_values_not_shown"

// AnswerIsOptionLabel is the reason code of a reply that sent an option's label.
// The request stays open for a new message that sends the option's value.
const AnswerIsOptionLabel = "answer_is_option_label"

// AnswersDoNotMatch is the reason code of a reply that left out a required
// question, named an unknown one or gave an answer its question does not take.
// The request stays open for a corrected answer under a new message ID.
const AnswersDoNotMatch = "answers_do_not_match"

// QuestionReplaced is the reason code of a reply that names another question
// than the open one with the same request ID. The open one still needs an answer.
const QuestionReplaced = "question_replaced"

// QuestionNeedsAnswer is the reason code of a decline or cancel for a request
// whose provider only takes an answer. The request stays open.
const QuestionNeedsAnswer = "question_needs_answer"

// MessageTooLarge is the reason code of a message that cannot be saved whole.
const MessageTooLarge = "message_too_large"

// Error keeps the actionable public category and the original local cause.
// Unknown faults never acquire retry permission through string matching.
type Error struct {
	ReasonCode string `json:"reason_code,omitempty"`
	Code       Code   `json:"code"`
	Stage      string `json:"stage"`
	NextAction string `json:"next_action"`
	// WinnerMessageID names the reply that already answered the request.
	WinnerMessageID string `json:"winner_message_id,omitempty"`
	// Message is the public text of a cause that says more than its code.
	Message string `json:"-"`
	cause   error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if message := reasonMessages[e.ReasonCode]; message != "" {
		return message
	}
	return publicMessages[e.Code]
}
func (e *Error) Unwrap() error { return e.cause }

func Failure(code Code, stage string, cause error) *Error {
	return &Error{Code: code, Stage: stage, NextAction: "stop_and_report", cause: cause}
}

func Classify(stage string, err error) *Error {
	if known := typedReadFailure(err); known != nil {
		return known
	}
	if taskretirement.PrunedOnly(err) {
		// Retention consumed the ID and removed its records; nothing retries.
		result := Failure(TaskPruned, stage, err)
		result.NextAction = "none"
		return result
	}
	if refused := rootrefusal.Of(err); refused != nil {
		// Nothing below the root was read, so no evidence class applies.
		result := Failure(ObservationFailed, stage, err)
		if refused.ReasonCode == rootrefusal.SchemaUnsupported {
			result.Code = UnsupportedFeature
		}
		result.ReasonCode, result.Message = refused.ReasonCode, refused.Error()
		return result
	}
	code := classifyControlFault(stage, err)
	result := Failure(code, stage, err)
	if code == ControlBusy || code == ObservationTimeout || (code == ObservationFailed && prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, commandstatus.ErrStatusTransient) })) {
		result.NextAction = "retry_later"
	}
	explainRefusal(result)
	explainCause(result)
	return result
}

// explainRefusal adds what the refused caller can act on. Its code was
// chosen only because no other fault is present.
func explainRefusal(result *Error) {
	var answered *taskinteraction.ReplyConflictError
	var unavailable *taskinteraction.UnavailableError
	switch {
	case result.Code == UnsupportedFeature && errors.Is(result.cause, taskdir.ErrConnectorDisabled):
		result.ReasonCode, result.Message = ConnectorNotEnabled, connectorNotEnabledMessage
	case result.Code == InteractionRequestInvalid:
		explainInvalidRequest(result)
	case result.Code == InteractionConflict && errors.As(result.cause, &answered):
		result.ReasonCode, result.WinnerMessageID = RequestAlreadyAnswered, answered.WinnerMessageID
	case result.Code == InteractionUnavailable && errors.As(result.cause, &unavailable):
		result.ReasonCode = string(unavailable.Reason)
		if unavailable.Reason.Passing() {
			result.NextAction = "retry_later"
		}
	}
}

// explainInvalidRequest names what is wrong with the message itself.
func explainInvalidRequest(result *Error) {
	var tooLarge *taskinteraction.TooLargeError
	switch {
	case errors.As(result.cause, &tooLarge):
		result.ReasonCode, result.NextAction = MessageTooLarge, "correct_request"
	case errors.Is(result.cause, choice.ErrValuesNotShown):
		result.ReasonCode = OptionValuesNotShown
	case errors.Is(result.cause, choice.ErrLabel):
		result.ReasonCode, result.NextAction = AnswerIsOptionLabel, "correct_request"
	case errors.Is(result.cause, selection.ErrMismatch):
		result.ReasonCode, result.NextAction = AnswersDoNotMatch, "correct_request"
	case errors.Is(result.cause, askedquestion.ErrReplaced):
		result.ReasonCode, result.NextAction = QuestionReplaced, "correct_request"
	case errors.Is(result.cause, dismissal.ErrNotDismissible):
		result.ReasonCode, result.NextAction = QuestionNeedsAnswer, "correct_request"
	}
}

func classifyReadFault(stage string, err error) Code {
	if code, refused := interactionRefusal(err); refused {
		return code
	}
	switch {
	case errors.Is(err, logrange.ErrObjectReplaced):
		return LogObjectReplaced
	case errors.Is(err, logrange.ErrTruncated):
		return LogTruncated
	case errors.Is(err, logrange.ErrCursor):
		return InvalidCursor
	case errors.Is(err, taskcurrentqueue.ErrCurrentSupervisorUnavailable):
		return SupervisorUnavailable
	case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return EvidenceInvalid
	case task.RecordAbsent(err) && stage == "task":
		return TaskNotFound
	case stage == "evidence":
		return EvidenceInvalid
	default:
		return ObservationFailed
	}
}

// interactionRefusal keeps a storage or cleanup fault beside a refusal from
// being reported as the refusal alone.
func interactionRefusal(err error) (Code, bool) {
	refusals := []struct {
		cause error
		code  Code
	}{
		{taskinteraction.ErrInteractionUnavailable, InteractionUnavailable},
		{taskinteraction.ErrInteractionConflict, InteractionConflict},
		{taskinteraction.ErrInteractionClosed, InteractionClosed},
		{taskinteraction.ErrInteractionRequest, InteractionRequestInvalid},
	}
	details := []error{author.ErrInvalid, choice.ErrInvalid, choice.ErrLabel, choice.ErrValuesNotShown, selection.ErrInvalid, selection.ErrMismatch, dismissal.ErrInvalid, dismissal.ErrNotDismissible, askedquestion.ErrReplaced}
	for _, refusal := range refusals {
		if errors.Is(err, refusal.cause) {
			return refusal.code, prooferr.AllErrorCauses(err, func(cause error) bool {
				return errors.Is(cause, refusal.cause) || slices.ContainsFunc(details, func(detail error) bool { return errors.Is(cause, detail) })
			})
		}
	}
	return "", false
}

func typedReadFailure(err error) *Error {
	if taskdir.CleanupFault(err) {
		return nil
	}
	var known *Error
	if errors.As(err, &known) && prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(known, cause) }) {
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
	case errors.Is(err, prooferr.ErrUncertainDurability):
		// A failed proof says nothing about the evidence it read, so no
		// evidence, identity or absence class is decided beside it.
		return ObservationFailed
	case prooferr.DecisionIs(err, task.ErrEvidenceFault), prooferr.DecisionIs(err, task.ErrInvariantFault):
		return EvidenceInvalid
	case prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, context.Canceled) }):
		return Cancelled
	case pureObservationTimeout(err):
		return ObservationTimeout
	case errors.Is(err, taskfault.ErrUnsupportedSchema), errors.Is(err, taskdir.ErrConnectorDisabled):
		return UnsupportedFeature
	case stage == "guard" && prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return RootMismatch
	case lockcontention.Only(err), expiredLockWait(err):
		return ControlBusy
	default:
		return classifyReadFault(stage, err)

	}
}

// expiredLockWait reports a bounded wait for a lock that somebody else held
// until its deadline. Nothing was read or written under that lock.
func expiredLockWait(err error) bool {
	return errors.Is(err, task.ErrLockBusy) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, context.DeadlineExceeded)
	})
}

func pureObservationTimeout(err error) bool {
	deadline := errors.Is(err, context.DeadlineExceeded)
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		// A queue's unknown marker is compatible with a timeout only when the
		// observation actually reached its deadline. Other faults stay faults.
		return errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, queueprotocol.ErrInFlight) || (deadline && errors.Is(cause, queueprotocol.ErrUnknown))
	})
}
