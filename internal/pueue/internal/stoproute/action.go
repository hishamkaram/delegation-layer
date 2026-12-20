package stoproute

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Action(state protocol.State) (string, error) {
	switch state {
	case protocol.StateStashed, protocol.StateQueued:
		return "remove", nil
	case protocol.StateRunning:
		return "kill", nil
	case protocol.StateEnded:
		return "", nil
	case protocol.StateUnknown:
		return "", protocol.ErrUnknown
	default:
		return "", protocol.ErrUnknown
	}
}
