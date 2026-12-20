package queueobservation

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// InspectionObservation is positive only when one exact labeled job belongs
// to the saved group with its expected scheduling policy.
type InspectionObservation struct {
	Binding                        supervisorref.SupervisorRef
	Identity                       protocol.InspectionIdentity
	Job                            queuestatus.Job
	Matched                        bool
	Pending                        *transport.Pending
	TerminalEventRegistrationKnown bool
	TerminalEventRegistered        bool
}

func MatchInspection(snapshot queuestatus.QueueSnapshot, identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) (InspectionObservation, error) {
	identity = SnapshotInspection(identity)
	unknown := InspectionObservation{Binding: binding, Identity: identity}
	if validationErr := ValidateInspection(identity); validationErr != nil {
		return unknown, validationErr
	}
	if err := ValidateQueueBinding(identity, binding); err != nil {
		return unknown, err
	}
	if groupErr := ValidateGroup(snapshot, identity); groupErr != nil {
		return unknown, groupErr
	}

	matches := 0
	var job queuestatus.Job
	for _, candidate := range snapshot.Jobs {
		if candidate.Label == nil || *candidate.Label != identity.Label() {
			continue
		}
		matches++
		job = candidate
	}
	if matches != 1 || job.Group != identity.Group() || job.State == protocol.StateUnknown ||
		(identity.NumericTaskID != nil && *identity.NumericTaskID != job.ID) {
		return unknown, protocol.ErrUnknown
	}
	return InspectionObservation{Binding: binding, Identity: identity, Job: job, Matched: true}, nil
}

func ValidateGroup(snapshot queuestatus.QueueSnapshot, identity protocol.InspectionIdentity) error {
	group, ok := snapshot.Groups[identity.Group()]
	parallel := uint64(1)
	if identity.Group() == "default" {
		parallel = 0
	}
	if !ok || group.Status != "Running" || group.ParallelTasks != parallel {
		return protocol.ErrUnknown
	}
	return nil
}

func ValidateInspection(identity protocol.InspectionIdentity) error {
	if err := recordid.ValidateRootID(identity.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(identity.TaskID); err != nil {
		return err
	}
	if identity.Group() != protocol.InspectionGroup(identity.RootID) && identity.Group() != "default" {
		return taskfault.ErrIdentityMismatch
	}
	if identity.NumericTaskID != nil && *identity.NumericTaskID < 0 {
		return protocol.ErrUnknown
	}
	return nil
}

func SnapshotInspection(identity protocol.InspectionIdentity) protocol.InspectionIdentity {
	if identity.NumericTaskID != nil {
		id := *identity.NumericTaskID
		identity.NumericTaskID = &id
	}
	return identity
}

func ValidateQueueBinding(identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) error {
	if identity.Group() == "default" {
		if _, private := supervisorroot.ForConfig(binding.ConfigPath); !private {
			return protocol.ErrConfiguration
		}
	}
	return nil
}
