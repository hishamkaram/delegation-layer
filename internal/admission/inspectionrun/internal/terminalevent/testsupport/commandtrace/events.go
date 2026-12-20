package commandtrace

import (
	"slices"
	"sync"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

type Recorder struct {
	mu     sync.Mutex
	events []queueprotocol.CommandEvent
}

func (commands *Recorder) Observe(event queueprotocol.CommandEvent) {
	commands.mu.Lock()
	defer commands.mu.Unlock()
	event.Argv = slices.Clone(event.Argv)
	commands.events = append(commands.events, event)
}

func (commands *Recorder) Snapshot() []queueprotocol.CommandEvent {
	commands.mu.Lock()
	defer commands.mu.Unlock()
	return slices.Clone(commands.events)
}
