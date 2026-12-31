// Package outbox makes sure that a message a person sent once is saved at most
// once. Each task has at most one message whose save is not settled.
package outbox

import (
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// Letter is one message. Nothing in it changes after it was posted.
type Letter struct {
	Task    string
	Message taskinteraction.InteractionMessage
	// Question is the sequence of the question that a reply answers.
	Question uint64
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

// Withdraw takes back a message whose save never began.
func (b *Box) Withdraw(task string) { delete(b.letters, task) }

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
	// Ignored belongs to a message that was settled before.
	Ignored Result = iota
	// Saved means that the task's records hold the message.
	Saved
	// Refused means that they do not and never will under this ID.
	Refused
	// Open means that nobody knows.
	Open
)

// Answer settles a message by the answer to its save, if that answer can.
func (b *Box) Answer(task string, answer record.Submission) Result {
	held := b.letters[task]
	if held == nil || held.letter.Message.ID != answer.MessageID {
		return Ignored
	}
	switch {
	case answer.Delivery != nil:
		delete(b.letters, task)
		return Saved
	case answer.Error != nil && definite(taskread.Code(answer.Error.Code)):
		delete(b.letters, task)
		return Refused
	}
	held.state, held.problem = Unclear, "the save gave no answer"
	if answer.Error != nil {
		held.problem = answer.Error.Message
	}
	return Open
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
