// Package answer splits what Antigravity writes in one interactive turn into the
// answer to the brief and the answers to guidance. It keeps no answer text.
//
// Every message of the main agent belongs to the answer, as in print mode. When
// Antigravity answers a prompt, a message that it is still writing stays whole in
// the section it began in, and the next message starts a new section.
package answer

import (
	"bytes"
	"fmt"
	"io"

	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Section is the text that answers one prompt, or several that Antigravity
// answered together.
type Section struct {
	Origin   answers.Origin
	Size     int64
	Nonblank bool
}

// Text observes the messages of one turn in order. Its zero value only surveys
// them.
type Text struct {
	sections []Section
	current  message
	// answered is true once Antigravity answered a prompt, so that what follows
	// also answers guidance.
	answered bool
	// split is true from a prompt's answer until the next message begins.
	split   bool
	publish *publisher
	sinkErr error
}

// Chunk adds one piece of a message. A message without an ID continues the
// previous one if that has none either.
func (t *Text) Chunk(messageID string, text providerjson.Value) error {
	if !t.current.begun || t.current.id != messageID {
		if err := t.begin(messageID); err != nil {
			return err
		}
	}
	t.current.chunks++
	if err := text.CopyString(t); err != nil {
		if t.sinkErr != nil {
			return t.sinkErr
		}
		return fmt.Errorf("%w: answer text: %w", acpwire.ErrProtocol, err)
	}
	return nil
}

func (t *Text) begin(messageID string) error {
	t.current = message{id: messageID, begun: true}
	if len(t.sections) > 0 && !t.split {
		return nil
	}
	t.split = false
	origin := answers.Caller
	if t.answered {
		origin = answers.Guidance
	}
	t.sections = append(t.sections, Section{Origin: origin})
	if t.publish == nil {
		return nil
	}
	t.sinkErr = t.publish.enter(len(t.sections) - 1)
	return t.sinkErr
}

// Write takes the decoded text of the current chunk.
func (t *Text) Write(data []byte) (int, error) {
	section := &t.sections[len(t.sections)-1]
	section.Size += int64(len(data))
	section.Nonblank = section.Nonblank || len(bytes.TrimSpace(data)) > 0
	t.current.observe(data)
	if t.publish == nil {
		return len(data), nil
	}
	n, err := t.publish.write(len(t.sections)-1, data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	t.sinkErr = err
	return n, err
}

// Answered records that Antigravity answered a prompt. failed is true when the
// message it ended on is a failure notice instead of an answer.
func (t *Text) Answered() (failed bool) {
	t.answered, t.split = true, true
	return t.current.failureNotice()
}

// Sections returns what was observed so far.
func (t *Text) Sections() []Section { return t.sections }

// SinkErr is a failure to publish, which says nothing about the evidence.
func (t *Text) SinkErr() error { return t.sinkErr }
