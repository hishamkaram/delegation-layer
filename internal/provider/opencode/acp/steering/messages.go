// Package steering tracks the guidance messages sent into one running OpenCode
// turn, so each gets at most one native response.
package steering

import (
	"errors"
	"fmt"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Limit bounds the guidance one turn takes. Every message can add one answer to
// the result, so this also bounds what a replay keeps.
const Limit = 1024

var errResponse = errors.New("OpenCode answered guidance that was not sent, or answered it twice")

// Messages holds the IDs sent in one turn. Its zero value is empty and ready.
type Messages struct {
	// answered maps each known message to whether its response arrived.
	answered map[string]bool
}

// Send records a message that is about to be written.
func (m *Messages) Send(id string) error {
	if _, sent := m.answered[id]; sent {
		return taskinteraction.ErrInteractionConflict
	}
	if len(m.answered) >= Limit {
		return fmt.Errorf("%w: a turn takes at most %d guidance messages", taskinteraction.ErrInteractionUnavailable, Limit)
	}
	m.set(id, false)
	return nil
}

// Answer records the response to a message this turn sent.
func (m *Messages) Answer(id string) error {
	if answered, sent := m.answered[id]; !sent || answered {
		return errResponse
	}
	m.set(id, true)
	return nil
}

// Replay records a response read back from saved output, which does not show
// what was sent. A repeated response is still refused.
func (m *Messages) Replay(id string) error {
	if m.answered[id] || len(m.answered) >= Limit {
		return errResponse
	}
	m.set(id, true)
	return nil
}

func (m *Messages) set(id string, answered bool) {
	if m.answered == nil {
		m.answered = map[string]bool{}
	}
	m.answered[id] = answered
}
