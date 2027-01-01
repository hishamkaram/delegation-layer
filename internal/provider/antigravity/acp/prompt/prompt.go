// Package prompt owns the prompts of one interactive Antigravity turn: how each
// is sent, and which still wait for their answer. Antigravity takes a second
// session/prompt as guidance for the turn that is running and answers each
// prompt by its own ID, so the turn ends when none is left.
package prompt

import (
	"errors"
	"fmt"
	"strings"

	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	// Brief is the ID of the task's own prompt.
	Brief = "delegate-brief"
	// steerPrefix starts the ID of a guidance prompt, before its message ID.
	steerPrefix = "delegate-steer-"

	// Limit bounds the guidance one turn takes. Each message can add a section
	// to the result, so this also bounds what a replay keeps.
	Limit = 1024

	// Antigravity runs a slash command when the text of a prompt starts with
	// one. These lines come first, so the requester's text never does.
	briefHeader    = "Delegated task brief. The exact task from the requester follows the blank line."
	guidanceHeader = "Guidance for the delegated task. The exact message from the requester follows the blank line."
)

var errAnswer = errors.New("answer to a prompt that was not sent, or that was already answered")

// Steer returns the prompt ID of a guidance message.
func Steer(messageID string) string { return steerPrefix + messageID }

// MessageID returns the guidance message that a prompt ID names.
func MessageID(id string) (messageID string, guidance bool) {
	return strings.CutPrefix(id, steerPrefix)
}

// ID reads the ID of a response. own is false when it answers another request,
// which has an integer ID.
func ID(value providerjson.Value) (id string, own bool, err error) {
	raw, err := value.Raw(acpwire.MaxRequestIDBytes)
	if err != nil {
		return "", false, fmt.Errorf("%w: response id: %w", acpwire.ErrProtocol, err)
	}
	if len(raw) == 0 || raw[0] != '"' {
		return "", false, nil
	}
	if id, err = value.String(acpwire.MaxRequestIDBytes); err != nil {
		return "", true, fmt.Errorf("%w: response id: %w", acpwire.ErrProtocol, err)
	}
	if messageID, guidance := MessageID(id); id != Brief && (!guidance || recordid.ValidateTaskID(messageID) != nil) {
		return "", true, fmt.Errorf("%w: response id is not an adapter request id", acpwire.ErrProtocol)
	}
	return id, true, nil
}

// Encode returns the frame that sends text as the prompt id.
func Encode(id, session, text string) ([]byte, error) {
	header := briefHeader
	if id != Brief {
		header = guidanceHeader
	}
	content, err := acpwire.TextPrompt(header + "\n\n" + text)
	if err != nil {
		return nil, err
	}
	return acpwire.EncodeRequest(id, acpwire.MethodSessionPrompt, acpwire.PromptParams{SessionID: session, Prompt: content})
}

// Log holds which prompts were sent and answered. Saved output does not show
// what was sent, so a replay also takes an answer to guidance it did not see.
type Log struct {
	Replay bool
	// answered maps each known prompt to whether its answer arrived.
	answered map[string]bool
	open     int
}

// Sent records a prompt that is about to be written. It waits from this moment,
// so an answer to an earlier prompt cannot end the turn before it is written.
func (l *Log) Sent(id string) error {
	if _, known := l.answered[id]; known {
		return taskinteraction.ErrInteractionConflict
	}
	if len(l.answered) > Limit {
		return fmt.Errorf("%w: a turn takes at most %d guidance messages", taskinteraction.ErrInteractionUnavailable, Limit)
	}
	l.set(id, false)
	l.open++
	return nil
}

// Answered records the one answer to a prompt.
func (l *Log) Answered(id string) error {
	answered, known := l.answered[id]
	switch {
	case known && !answered:
		l.open--
	case known || !l.Replay || len(l.answered) > Limit:
		return fmt.Errorf("%w: %w", acpwire.ErrProtocol, errAnswer)
	}
	l.set(id, true)
	return nil
}

func (l *Log) set(id string, answered bool) {
	if l.answered == nil {
		l.answered = map[string]bool{}
	}
	l.answered[id] = answered
}

// Waiting reports whether a prompt known to be sent has no answer yet.
func (l *Log) Waiting() bool { return l.open > 0 }

// BriefAnswered reports whether the task's own prompt was answered.
func (l *Log) BriefAnswered() bool { return l.answered[Brief] }
