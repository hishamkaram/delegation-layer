package projected

import (
	"errors"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// WithholdQueue retains only pending ownership from a queue whose proof
// failed. Call it before deriving any liveness from that row. Independent
// observations, such as an existing lifetime inspection, are unchanged.
func (o *Observation) WithholdQueue(observation queueobservation.Observation) queueobservation.Observation {
	o.AdmissionObserved, o.Admission = true, task.AdmissionUnknown
	o.Supervisor = nil
	o.Pending = ObservedPending(observation)
	return PendingQueue(observation)
}

// PendingQueue retains command ownership without exporting an unproven row.
func PendingQueue(observation queueobservation.Observation) queueobservation.Observation {
	return queueobservation.Observation{Pending: observation.Pending}
}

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
