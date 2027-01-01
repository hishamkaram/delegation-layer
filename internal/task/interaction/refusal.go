package interaction

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// brokenRules are the rules that a refused message or event can break. Each one
// stands beside its refusal and only says more about it.
var brokenRules = []error{
	author.ErrInvalid, choice.ErrInvalid, choice.ErrLabel, choice.ErrValuesNotShown,
	selection.ErrInvalid, selection.ErrMismatch, dismissal.ErrInvalid, dismissal.ErrNotDismissible,
}

// RefusedOnly reports whether refusal, with the rule that it names, is the whole
// error. A storage, cleanup or evidence fault beside it makes this false.
func RefusedOnly(err, refusal error) bool {
	return errors.Is(err, refusal) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, refusal) || slices.ContainsFunc(brokenRules, func(rule error) bool { return errors.Is(cause, rule) })
	})
}

// EventRefused reports whether an event itself was refused, for what it holds or
// because its interaction is over, and nothing else went wrong. A journal, close
// or evidence fault beside the refusal makes this false.
func EventRefused(err error) bool {
	var tooLarge *EventTooLargeError
	if errors.As(err, &tooLarge) && prooferr.Explains(tooLarge, err) {
		return true
	}
	return slices.ContainsFunc([]error{ErrInteractionRequest, ErrInteractionConflict, ErrInteractionClosed}, func(refusal error) bool {
		return RefusedOnly(err, refusal)
	})
}

// UnavailableReason says why a task takes no such message. Its values are public.
type UnavailableReason string

const (
	NotInteractive           UnavailableReason = "task_not_interactive"
	NotStarted               UnavailableReason = "task_not_started"
	NotReady                 UnavailableReason = "interaction_not_ready"
	ClarificationUnsupported UnavailableReason = "clarification_unsupported"
	SteeringUnsupported      UnavailableReason = "steering_unsupported"
)

// Passing reports a reason that ends once the task has started.
func (r UnavailableReason) Passing() bool { return r == NotStarted || r == NotReady }

// Refuses says why an open interaction takes no message of this kind. It is
// empty if the interaction takes them.
func (s InteractionState) Refuses(kind string) UnavailableReason {
	switch {
	case s.TurnID == "":
		return NotReady
	case kind == "reply" && !s.Capabilities.Clarification:
		return ClarificationUnsupported
	case kind == "steer" && !s.Capabilities.Steering:
		return SteeringUnsupported
	}
	return ""
}

// Describe says the reason to a person.
func (r UnavailableReason) Describe() string {
	switch r {
	case NotInteractive:
		return "the task was not started as interactive"
	case NotStarted:
		return "the task has not started"
	case NotReady:
		return "the task's provider is not ready for messages"
	case ClarificationUnsupported:
		return "the task does not take answers"
	case SteeringUnsupported:
		return "the task does not take guidance"
	default:
		return string(r)
	}
}

// UnavailableError refuses a message that the task cannot take, or not yet.
type UnavailableError struct{ Reason UnavailableReason }

func (e *UnavailableError) Error() string {
	return ErrInteractionUnavailable.Error() + ": " + e.Reason.Describe()
}

func (*UnavailableError) Unwrap() error { return ErrInteractionUnavailable }

// MessageReusedError refuses a message whose ID already belongs to a recorded
// message with other content.
type MessageReusedError struct{ MessageID string }

func (e *MessageReusedError) Error() string {
	return ErrInteractionConflict.Error() + ": message ID " + e.MessageID + " already belongs to other content"
}

func (*MessageReusedError) Unwrap() error { return ErrInteractionConflict }

// CursorPastEndError refuses a read from after the last recorded event.
type CursorPastEndError struct{ Last uint64 }

func (e *CursorPastEndError) Error() string {
	return fmt.Sprintf("%s: the last recorded event is %d", ErrInteractionRequest, e.Last)
}

func (*CursorPastEndError) Unwrap() error { return ErrInteractionRequest }

// EventTooLargeError refuses what a provider sent when it would not fit even an
// interaction that holds nothing else.
type EventTooLargeError struct{ Kind string }

func (e *EventTooLargeError) Error() string {
	return ErrInteractionRequest.Error() + ": the provider's " + e.Kind + " is too large to be saved"
}

func (*EventTooLargeError) Unwrap() []error {
	return []error{ErrInteractionRequest, controlrecord.ErrControlRecordTooBig}
}

// TooLargeError refuses a message whose saved record would pass Limit bytes.
type TooLargeError struct{ Limit int }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s: the message is too large; its saved form may have at most %d bytes", ErrInteractionRequest, e.Limit)
}

func (*TooLargeError) Unwrap() error { return ErrInteractionRequest }
