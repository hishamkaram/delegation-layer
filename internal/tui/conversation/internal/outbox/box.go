// Package outbox makes sure that a message a person sent once is saved at most
// once. Each task has at most one message whose save is not settled.
package outbox

import (
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// Letter is one message to a task. Nothing in it changes after it was posted.
type Letter struct {
	Task string
	unsent.Letter
}

type State uint8

const (
	// Saving is under way.
	Saving State = iota
	// Unclear means that the message may or may not be saved.
	Unclear
)

type outstanding struct {
	letter  Letter
	state   State
	problem string
}

// Box is the owner of every message that is not settled.
type Box struct{ letters map[string]*outstanding }

func New() *Box { return &Box{letters: map[string]*outstanding{}} }

// Post takes a message to save. It refuses a second one for the same task.
func (b *Box) Post(letter Letter) bool {
	if b.letters[letter.Task] != nil {
		return false
	}
	b.letters[letter.Task] = &outstanding{letter: letter}
	return true
}

// Restore takes a message that an earlier screen did not settle.
func (b *Box) Restore(letter Letter) {
	b.letters[letter.Task] = &outstanding{letter: letter, state: Unclear, problem: "the screen that sent it did not see the answer"}
}

// Unsettled returns the message of a task that is not settled, or nil.
func (b *Box) Unsettled(task string) *unsent.Letter {
	if held := b.letters[task]; held != nil {
		letter := held.letter.Letter
		return &letter
	}
	return nil
}

// Repeat returns the message whose save was unclear, to be saved again exactly
// as it was.
func (b *Box) Repeat(task string) (Letter, bool) {
	held := b.letters[task]
	if held == nil || held.state != Unclear {
		return Letter{}, false
	}
	held.state = Saving
	return held.letter, true
}

// Held returns the message of a task that is not settled, and why its save was
// unclear.
func (b *Box) Held(task string) (letter Letter, state State, problem string, found bool) {
	held := b.letters[task]
	if held == nil {
		return Letter{}, Saving, "", false
	}
	return held.letter, held.state, held.problem, true
}

// Result says what became of a save.
type Result uint8

const (
	// Open means that nobody knows.
	Open Result = iota
	// Saved means that the task's records hold the message.
	Saved
	// Refused means that they do not and never will under this ID.
	Refused
)

// Judge says what the answer to a save proves, and what went wrong if anything
// did.
func Judge(answer record.Submission) (result Result, problem string) {
	switch {
	case answer.Delivery != nil:
		return Saved, ""
	case answer.Error == nil:
		return Open, "the save gave no answer"
	case definite(taskread.Code(answer.Error.Code)):
		return Refused, answer.Error.Message
	}
	return Open, answer.Error.Message
}

// Unsaved judges a save that never began. An earlier save of the same message
// may still have worked.
func Unsaved(repeated bool) Result {
	if repeated {
		return Open
	}
	return Refused
}

// Settle takes what became of a save. It reports false if the message was
// settled before.
func (b *Box) Settle(task, messageID string, result Result, problem string) bool {
	held := b.letters[task]
	if held == nil || held.letter.Message.ID != messageID {
		return false
	}
	if result == Open {
		held.state, held.problem = Unclear, problem
	} else {
		delete(b.letters, task)
	}
	return true
}

// Seen settles a message that the task's own records show.
func (b *Box) Seen(task, messageID string) (letter Letter, settled bool) {
	held := b.letters[task]
	if held == nil || held.letter.Message.ID != messageID {
		return Letter{}, false
	}
	delete(b.letters, task)
	return held.letter, true
}

// definite lists the refusals that are decided before anything is saved, or
// that leave no task to save it in. Every other fault can hide a saved message.
func definite(code taskread.Code) bool {
	switch code {
	case taskread.InvalidRequest, taskread.InteractionUnavailable, taskread.InteractionConflict, taskread.InteractionClosed, taskread.InteractionRequestInvalid, taskread.TaskPruned:
		return true
	case taskread.RootMismatch, taskread.TaskNotFound, taskread.EvidenceInvalid, taskread.SupervisorUnavailable, taskread.ObservationTimeout, taskread.ControlBusy,
		taskread.UnsupportedFeature, taskread.LogObjectReplaced, taskread.LogTruncated, taskread.InvalidCursor, taskread.ResultUnavailable, taskread.Cancelled, taskread.ObservationFailed:
	}
	return false
}
