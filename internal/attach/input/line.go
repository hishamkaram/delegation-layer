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
	// QuestionSequence names the question that a reply answers, if it says so.
	QuestionSequence uint64
	Err              *LineError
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
	Question  *uint64             `json:"question_sequence,omitempty"`
	Answers   map[string][]string `json:"answers,omitempty"`
	Action    *string             `json:"action,omitempty"`
	Text      *string             `json:"text,omitempty"`
	Author    string              `json:"author,omitempty"`
}

// decode checks what the reply and steer commands check in their arguments.
// Whether the task takes the message is decided where every message is saved.
func decode(data []byte) (Line, *LineError) {
	// The JSON decoder would replace invalid bytes instead of refusing them.
	if !utf8.Valid(data) {
		return Line{}, invalid(errors.New("it is not valid UTF-8"))
	}
	var read message
	if err := controlrecord.DecodeStrict(data, &read); err != nil {
		return Line{}, invalid(err)
	}
	if err := recordid.ValidateTaskID(read.ID); err != nil {
		return Line{}, invalid(errors.New("its id must be 32 lowercase hexadecimal characters"))
	}
	if err := author.Validate(read.Author); err != nil {
		return Line{}, invalid(err)
	}
	decoded := Line{Message: taskinteraction.InteractionMessage{ID: read.ID, Kind: read.Kind, Author: read.Author}}
	if decoded.Message.Author == "" {
		decoded.Message.Author = author.CLI
	}
	switch read.Kind {
	case "reply":
		refused := read.reply(&decoded)
		return decoded, refused
	case "steer":
		if read.Text == nil || read.RequestID != nil || read.Question != nil || read.Answers != nil || read.Action != nil {
			return decoded, invalid(errors.New("a steer has text, and no request_id, question_sequence, answers or action"))
		}
		decoded.Message.Text = *read.Text
		return decoded, nil
	default:
		return decoded, invalid(errors.New("its kind must be reply or steer"))
	}
}

// reply fills in an answer to a question, or the way it ends without one.
func (m message) reply(decoded *Line) *LineError {
	if m.RequestID == nil || *m.RequestID == "" || (m.Answers == nil) == (m.Action == nil) || m.Text != nil {
		return invalid(errors.New("a reply has request_id and either answers or action, and no text"))
	}
	if m.Action != nil {
		if *m.Action != dismissal.Decline && *m.Action != dismissal.Cancel {
			return invalid(errors.New("its action must be decline or cancel"))
		}
		decoded.Message.Action = *m.Action
	}
	if m.Question != nil {
		if *m.Question == 0 {
			return invalid(errors.New("its question_sequence must be the sequence of a question"))
		}
		decoded.QuestionSequence = *m.Question
	}
	decoded.Message.RequestID, decoded.Message.Answers = *m.RequestID, m.Answers
	return nil
}
