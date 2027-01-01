// Package leaving holds a screen that is closing while operations still run.
// The person may stop waiting for them, but only on purpose.
package leaving

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/closing"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

type State struct{ confirming, forced bool }

// Key takes one key. It reports quit when the person no longer waits.
func (s *State) Key(key string) (quit bool) {
	switch key {
	case "f":
		s.confirming = true
	case "esc":
		s.confirming = false
	case "enter":
		s.forced = s.forced || s.confirming
	}
	return s.forced
}

// Forced reports that the person chose not to wait.
func (s *State) Forced() bool { return s.forced }

func (s *State) View(pending []session.Operation, width, height int) string {
	text := closing.Render(pending, width, height)
	if s.confirming {
		text += "\n\nEnter: force exit and print reconciliation references\nEsc: keep waiting"
	}
	return text
}
