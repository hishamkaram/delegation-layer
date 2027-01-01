package interaction

import "fmt"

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

// TooLargeError refuses a message whose saved record would pass Limit bytes.
type TooLargeError struct{ Limit int }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s: the message is too large; its saved form may have at most %d bytes", ErrInteractionRequest, e.Limit)
}

func (*TooLargeError) Unwrap() error { return ErrInteractionRequest }
