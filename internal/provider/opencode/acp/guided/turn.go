// Package guided selects the answers of a turn that took guidance while it ran.
//
// OpenCode finishes the message it is writing, reads the guidance, then goes on.
// The final message alone would lose an answer that was complete by then.
package guided

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/messageid"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// maxRunningTools bounds the tool calls tracked at once.
const maxRunningTools = 1024

// Message is one root message of the turn. Run is its place among them.
type Message struct {
	Run int64
	ID  messageid.ID
	At  stdoutline.Location
	// Tool means a tool call followed, so the text may only report progress.
	Tool bool
}

// Turn follows the root steps of one prompt. It keeps at most one message for
// each accepted guidance and never any text. A nil Turn follows nothing.
type Turn struct {
	last Message
	// writing means the last message can still grow.
	writing bool
	tools   map[string]struct{}
	// untracked means a tool call found no room in tools. It counts as running
	// until the next message, because its end would go unnoticed.
	untracked bool
	// waiting means guidance was accepted when nothing was being written, so the
	// next message may have started without it.
	waiting bool
	// early means the last message started that way. It was complete only if
	// another message follows without a tool call.
	early bool
	// unsure means a tool call followed an early message. The message is left out
	// unless it is the final one or later guidance keeps it.
	unsure bool
	kept   []Message
	// unclear are early messages left out because a tool call followed.
	unclear Unclear
	err     error
}

// Unclear counts messages that may have been answers but were left out.
type Unclear struct {
	Count int
	First stdoutline.Location
}

// Message observes one chunk of the message at place run.
func (t *Turn) Message(run int64, id messageid.ID, at stdoutline.Location) {
	if t == nil {
		return
	}
	if run == t.last.Run {
		if t.waiting {
			t.keep()
		}
		t.waiting, t.writing = false, true
		return
	}
	switch {
	case t.early:
		t.keep()
	case t.unsure:
		t.leaveOut()
	}
	t.last = Message{Run: run, ID: id, At: at}
	t.writing, t.early, t.waiting = true, t.waiting, false
	// A new message starts only after the tools of the step before it ended.
	clear(t.tools)
	t.untracked = false
}

// Accepted observes that OpenCode took a guidance message into the turn.
func (t *Turn) Accepted() {
	switch {
	case t == nil:
	case t.writing:
		t.keep()
	case len(t.tools) == 0 && !t.untracked:
		t.waiting = true
	}
	// OpenCode reads guidance taken during a tool before its next message.
}

// Update observes a session update other than message text. A child session's
// update, or one with unusable fields, is not a step of this turn.
func (t *Turn) Update(kind string, update providerjson.Value) {
	if t == nil || t.err != nil {
		return
	}
	switch kind {
	case "agent_thought_chunk", "tool_call", "tool_call_update":
	default:
		return
	}
	fields, err := update.Object("_meta", "toolCallId", "status")
	if err == nil {
		if child, childErr := ocwire.ChildTagged(fields); child || childErr != nil {
			return
		}
		err = t.step(kind, fields)
	}
	var field *fieldfault.FieldError
	if err != nil && !errors.As(err, &field) {
		t.err = fmt.Errorf("reading OpenCode ACP step: %w", err)
	}
}

func (t *Turn) step(kind string, fields map[string]providerjson.Value) error {
	if kind == "agent_thought_chunk" {
		t.writing = false
		return nil
	}
	id, err := text(fields, "toolCallId")
	if err != nil || id == "" {
		return err
	}
	if kind == "tool_call" {
		t.toolStarted(id)
	}
	status, err := text(fields, "status")
	if err == nil && (status == "completed" || status == "failed") {
		delete(t.tools, id)
	}
	return err
}

// text returns an optional string member, or "" when it is absent.
func text(fields map[string]providerjson.Value, name string) (string, error) {
	value, present := fields[name]
	if !present {
		return "", nil
	}
	return value.String(acpwire.MaxControlBytes)
}

func (t *Turn) toolStarted(id string) {
	if last := len(t.kept) - 1; last >= 0 && t.kept[last].Run == t.last.Run {
		t.kept[last].Tool = true
	}
	t.unsure = t.unsure || t.early
	t.writing, t.early, t.waiting = false, false, false
	if t.tools == nil {
		t.tools = map[string]struct{}{}
	}
	if _, tracked := t.tools[id]; !tracked && len(t.tools) == maxRunningTools {
		t.untracked = true
		return
	}
	t.tools[id] = struct{}{}
}

func (t *Turn) leaveOut() {
	if t.unclear.Count == 0 {
		t.unclear.First = t.last.At
	}
	t.unclear.Count++
	t.unsure = false
}

func (t *Turn) keep() {
	t.early, t.unsure = false, false
	if last := len(t.kept) - 1; last >= 0 && t.kept[last].Run == t.last.Run {
		return
	}
	t.kept = append(t.kept, t.last)
}

// Answers returns the kept messages in order, ending with the final one.
func (t *Turn) Answers() []Message {
	if t == nil || t.last.Run == 0 {
		return nil
	}
	answers := append([]Message(nil), t.kept...)
	if last := len(answers) - 1; last < 0 || answers[last].Run != t.last.Run {
		return append(answers, t.last)
	}
	answers[len(answers)-1].Tool = false
	return answers
}

// Unclear returns the messages left out because they may only report progress.
func (t *Turn) Unclear() Unclear {
	if t == nil {
		return Unclear{}
	}
	return t.unclear
}

// Fault returns the evidence read failure that interrupted the turn's steps. It
// is operational, never a property of the native stream.
func (t *Turn) Fault() error {
	if t == nil {
		return nil
	}
	return t.err
}
