package stagedrow

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Inspection(identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef, id int64) (queueobservation.InspectionObservation, error) {
	identity = queueobservation.SnapshotInspection(identity)
	if err := queueobservation.ValidateInspection(identity); err != nil {
		return queueobservation.InspectionObservation{}, err
	}
	if identity.NumericTaskID == nil || *identity.NumericTaskID != id || id < 0 {
		return queueobservation.InspectionObservation{}, protocol.ErrUnknown
	}
	label := identity.Label()
	observation := queueobservation.InspectionObservation{
		Binding:  binding,
		Identity: identity,
		Job: queuestatus.Job{
			ID:    id,
			Label: &label,
			State: protocol.StateStashed,
			Group: identity.Group(),
		},
		Matched: true,
	}
	if err := ValidateInspection(observation, binding); err != nil {
		return queueobservation.InspectionObservation{}, err
	}
	return observation, nil
}

func ValidateInspection(observation queueobservation.InspectionObservation, binding supervisorref.SupervisorRef) error {
	if !observation.Matched || observation.Binding != binding || observation.Job.State != protocol.StateStashed || observation.Job.ID < 0 || observation.Job.Group != observation.Identity.Group() || observation.Job.Label == nil || *observation.Job.Label != observation.Identity.Label() {
		return protocol.ErrUnknown
	}
	if observation.Identity.NumericTaskID == nil || *observation.Identity.NumericTaskID != observation.Job.ID {
		return protocol.ErrUnknown
	}
	return queueobservation.ValidateInspection(observation.Identity)
}

func InspectionIdentityWithID(identity protocol.InspectionIdentity, id int64) (protocol.InspectionIdentity, error) {
	identity = queueobservation.SnapshotInspection(identity)
	if id < 0 {
		return identity, protocol.ErrUnknown
	}
	if identity.NumericTaskID != nil && *identity.NumericTaskID != id {
		return identity, taskfault.ErrIdentityMismatch
	}
	identity.NumericTaskID = &id
	return identity, nil
}
