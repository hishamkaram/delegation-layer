package projected

import (
	"errors"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
)

func ObservedPending(observation queueobservation.Observation) PendingKind {
	if observation.Pending == nil {
		return ""
	}
	return PendingSupervisor
}

// UncertaintyPending describes a pure supervisor uncertainty that observed no
// queue row. Only a retained in-flight command is pending; ErrUnknown alone
// proves no unfinished command.
func UncertaintyPending(err error) PendingKind {
	if errors.Is(err, queueprotocol.ErrInFlight) {
		return PendingSupervisor
	}
	return ""
}
