package input

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/reason"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// Reason says why a line holds no message. Its values are public.
type Reason string

const (
	Invalid Reason = "input_line_invalid"
	TooLong Reason = "input_line_too_long"
)

// LineError refuses one line. The lines after it are still read.
type LineError struct {
	Reason Reason
	cause  string
}

func (e *LineError) Error() string { return e.cause }

// Line is one line of input: a message, or the reason that it is none.
type Line struct {
	// Number counts the lines of this input from 1.
	Number  uint64
	Message taskinteraction.InteractionMessage
	Err     *LineError
}

func tooLong() *LineError {
	return &LineError{Reason: TooLong, cause: fmt.Sprintf("the line is longer than %d bytes", MaxLineBytes)}
}

// invalid keeps the cause short, because it can quote the line.
func invalid(cause error) *LineError {
	text, err := reason.Bound(cause.Error())
	if err != nil {
		text = "unreadable text"
	}
	return &LineError{Reason: Invalid, cause: "the line is not one message: " + text}
}

// message is the public form of one line. The strict decoder requires every
// field without omitempty. The pointers tell a missing field from an empty one.
type message struct {
	Kind      string              `json:"kind"`
	ID        string              `json:"id"`
	RequestID *string             `json:"request_id,omitempty"`
	Answers   map[string][]string `json:"answers,omitempty"`
	Action    *string             `json:"action,omitempty"`
	Text      *string             `json:"text,omitempty"`
	Author    string              `json:"author,omitempty"`
}

// decode checks what the reply and steer commands check in their arguments.
// Whether the task takes the message is decided where every message is saved.
func decode(data []byte) (taskinteraction.InteractionMessage, *LineError) {
	var none taskinteraction.InteractionMessage
	// The JSON decoder would replace invalid bytes instead of refusing them.
	if !utf8.Valid(data) {
		return none, invalid(errors.New("it is not valid UTF-8"))
	}
	var read message
	if err := controlrecord.DecodeStrict(data, &read); err != nil {
		return none, invalid(err)
	}
	if err := recordid.ValidateTaskID(read.ID); err != nil {
		return none, invalid(errors.New("its id must be 32 lowercase hexadecimal characters"))
	}
	if err := author.Validate(read.Author); err != nil {
		return none, invalid(err)
	}
	decoded := taskinteraction.InteractionMessage{ID: read.ID, Kind: read.Kind, Author: read.Author}
	if decoded.Author == "" {
		decoded.Author = author.CLI
	}
	switch read.Kind {
	case "reply":
		if read.RequestID == nil || *read.RequestID == "" || (read.Answers == nil) == (read.Action == nil) || read.Text != nil {
			return decoded, invalid(errors.New("a reply has request_id and either answers or action, and no text"))
		}
		decoded.RequestID, decoded.Answers = *read.RequestID, read.Answers
		if read.Action != nil {
			if *read.Action != dismissal.Decline && *read.Action != dismissal.Cancel {
				return decoded, invalid(errors.New("its action must be decline or cancel"))
			}
			decoded.Action = *read.Action
		}
	case "steer":
		if read.Text == nil || read.RequestID != nil || read.Answers != nil || read.Action != nil {
			return decoded, invalid(errors.New("a steer has text, and no request_id, answers or action"))
		}
		decoded.Text = *read.Text
	default:
		return decoded, invalid(errors.New("its kind must be reply or steer"))
	}
	return decoded, nil
}
