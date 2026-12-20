package stagedrow

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Ordinary(identity protocol.Identity, binding supervisorref.SupervisorRef, id int64) (queueobservation.Observation, error) {
	identity = queueobservation.Snapshot(identity)
	if err := queueobservation.Validate(identity); err != nil {
		return queueobservation.Observation{}, err
	}
	if identity.NumericTaskID == nil || *identity.NumericTaskID != id || id < 0 {
		return queueobservation.Observation{}, protocol.ErrUnknown
	}
	observation := queueobservation.Observation{
		Matched:       true,
		State:         protocol.StateStashed,
		Group:         "default",
		Identity:      identity,
		Binding:       binding,
		NumericTaskID: id,
	}
	if err := ValidateOrdinary(observation, binding); err != nil {
		return queueobservation.Observation{}, err
	}
	return observation, nil
}

func ValidateOrdinary(observation queueobservation.Observation, binding supervisorref.SupervisorRef) error {
	if !observation.Matched || observation.State != protocol.StateStashed || observation.Group != "default" || observation.NumericTaskID < 0 || observation.Binding != binding {
		return protocol.ErrUnknown
	}
	if observation.Identity.NumericTaskID == nil || *observation.Identity.NumericTaskID != observation.NumericTaskID {
		return protocol.ErrUnknown
	}
	if err := queueobservation.Validate(observation.Identity); err != nil {
		return err
	}
	return nil
}

func IdentityWithID(identity protocol.Identity, id int64) (protocol.Identity, error) {
	identity = queueobservation.Snapshot(identity)
	if id < 0 {
		return identity, protocol.ErrUnknown
	}
	if identity.NumericTaskID != nil && *identity.NumericTaskID != id {
		return identity, taskfault.ErrIdentityMismatch
	}
	identity.NumericTaskID = &id
	return identity, nil
}
