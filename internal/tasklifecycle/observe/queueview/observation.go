package queueview

import (
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type SupervisorObservation struct {
	Matched       bool   `json:"matched"`
	State         string `json:"state"`
	NumericTaskID *int64 `json:"numeric_task_id,omitempty"`
}

func DescribeSupervisor(observation queueobservation.Observation) *SupervisorObservation {
	var id *int64
	if observation.Matched {
		id = &observation.NumericTaskID
	} else {
		if observedID := observation.Identity.NumericTaskID; observedID != nil {
			copied := *observedID
			id = &copied
		}
	}
	return &SupervisorObservation{Matched: observation.Matched, State: string(observation.State), NumericTaskID: id}
}

func LivenessFromQueue(state queueprotocol.State) task.Liveness {
	switch state {
	case queueprotocol.StateUnknown:
		return task.LivenessUndetermined
	case queueprotocol.StateQueued, queueprotocol.StateStashed:
		return task.LivenessRunning
	case queueprotocol.StateRunning:
		return task.LivenessRunning
	case queueprotocol.StateEnded:
		return task.LivenessEnded
	default:
		return task.LivenessUndetermined
	}
}
