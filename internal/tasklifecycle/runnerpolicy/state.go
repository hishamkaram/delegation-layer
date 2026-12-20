package runnerpolicy

import (
	"errors"
	"fmt"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func RunnerStartStateError(state queueprotocol.State) error {
	switch state {
	case queueprotocol.StateQueued, queueprotocol.StateStashed, queueprotocol.StateRunning:
		return nil
	case queueprotocol.StateEnded:
		return errors.New("supervisor task ended before runner start")
	case queueprotocol.StateUnknown:
		return fmt.Errorf("%w: supervisor task state unknown before runner start", queueprotocol.ErrUnknown)
	default:
		return fmt.Errorf("%w: unsupported supervisor task state %q before runner start", queueprotocol.ErrUnknown, state)
	}
}
