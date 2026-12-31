// Package guidance decides what Codex has proven about each guidance message.
//
// Accepting the request proves only that Codex queued the message. Codex
// returns the message, under the ID Delegate gave it, once the message has
// entered the turn's input. The two reports can arrive in either order.
package guidance

import (
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type report struct {
	answered bool
	refused  bool
	returned bool
}

// Tracker holds the reports for one turn. Entries are kept for the whole turn,
// so a repeated report is recognized instead of counted twice.
type Tracker struct {
	replay   bool
	messages map[string]*report
}

// New tracks messages as they are sent.
func New() *Tracker { return &Tracker{messages: map[string]*report{}} }

// NewReplay reads sealed output, which does not contain the sent requests.
// Delegate is the only client on the transport, so the first report with a
// Delegate message ID stands for the message.
func NewReplay() *Tracker {
	tracker := New()
	tracker.replay = true
	return tracker
}

// Send registers a message before its request is written.
func (t *Tracker) Send(id string) error {
	if _, known := t.messages[id]; known {
		return taskinteraction.ErrInteractionConflict
	}
	if len(t.messages) >= cxcontract.MaxTrackedItems {
		return taskinteraction.ErrInteractionUnavailable
	}
	t.messages[id] = &report{}
	return nil
}

// Accepted records that Codex queued the message. It proves no delivery.
func (t *Tracker) Accepted(id string) error { return t.answer(id, false) }

// Refused records that Codex did not take the message.
func (t *Tracker) Refused(id string) error { return t.answer(id, true) }

func (t *Tracker) answer(id string, refused bool) error {
	message, err := t.lookup(id)
	if err != nil {
		return err
	}
	if message == nil {
		return taskinteraction.ErrInteractionRequest
	}
	if message.answered || (refused && message.returned) {
		return taskinteraction.ErrInteractionConflict
	}
	message.answered, message.refused = true, refused
	return nil
}

// Returned reports whether this is the first proof that a message Delegate
// sent entered the turn. A message from elsewhere proves nothing.
func (t *Tracker) Returned(id string) (bool, error) {
	message, err := t.lookup(id)
	if err != nil || message == nil || message.returned {
		return false, err
	}
	if message.refused {
		return false, taskinteraction.ErrInteractionConflict
	}
	message.returned = true
	return true, nil
}

// lookup returns nil for a message Delegate did not send.
func (t *Tracker) lookup(id string) (*report, error) {
	if message, known := t.messages[id]; known {
		return message, nil
	}
	if !t.replay || !isMessageID(id) {
		return nil, nil
	}
	if err := t.Send(id); err != nil {
		return nil, err
	}
	return t.messages[id], nil
}

func isMessageID(id string) bool { return recordid.ValidateTaskID(id) == nil }
