package diagnostics

import (
	"context"
	"errors"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
)

type Message struct {
	Text        string
	RootInvalid bool
}

func New() *Sink {
	return &Sink{events: make(chan Message, 50)}
}

// Sink has one invocation owner. Late callbacks never write to the
// terminal, and a full diagnostics queue never blocks infrastructure cleanup.
type Sink struct {
	mu     sync.Mutex
	events chan Message
	closed bool
}

func (d *Sink) Close() { d.mu.Lock(); defer d.mu.Unlock(); d.closed = true }
func (d *Sink) Drain(ctx context.Context, publish func(tea.Msg)) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case text := <-d.events:
			publish(text)
		}
	}
}

func (d *Sink) Report(err error) {
	if err == nil {
		return
	}
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return
	}
	text := terminal.Safe(err.Error())
	if len(text) > 2048 {
		text = text[:2048] + "…"
	}
	select {
	case d.events <- Message{Text: text, RootInvalid: errors.Is(err, history.ErrRootChanged)}:
	default:
	}
}
