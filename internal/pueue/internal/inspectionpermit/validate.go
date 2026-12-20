package inspectionpermit

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Submission and Stop describe immutable journal evidence. A reader cannot
// consume either permit. Only the leased command owner receives that capability.
type Submission interface {
	InspectionSubmissionRootID() string
	InspectionSubmissionTaskID() string
	InspectionSubmissionSupervisor() supervisorref.SupervisorRef
}

type Stop interface {
	InspectionStopRootID() string
	InspectionStopTaskID() string
	InspectionStopNumericTaskID() *int64
	InspectionStopSupervisor() supervisorref.SupervisorRef
}

func Supervisor(candidate, expected supervisorref.SupervisorRef) error {
	if err := supervisorref.ValidateFreshSupervisorRef(candidate); err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if !supervisorref.SameSupervisorIdentity(candidate, expected) {
		return protocol.ErrBinding
	}
	return nil
}

func ValidateSubmission(permit Submission, identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) error {
	if identity.NumericTaskID != nil || permit.InspectionSubmissionRootID() != identity.RootID || permit.InspectionSubmissionTaskID() != identity.TaskID {
		return taskfault.ErrIdentityMismatch
	}
	if err := validateInspectionQueuePermit(permit, identity, binding); err != nil {
		return err
	}
	return Supervisor(permit.InspectionSubmissionSupervisor(), binding)
}

func ValidateStop(permit Stop, identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) error {
	if permit.InspectionStopRootID() != identity.RootID || permit.InspectionStopTaskID() != identity.TaskID {
		return taskfault.ErrIdentityMismatch
	}
	permitTarget := permit.InspectionStopNumericTaskID()
	if permitTarget == nil || *permitTarget != *identity.NumericTaskID {
		return taskfault.ErrIdentityMismatch
	}
	if err := validateInspectionQueuePermit(permit, identity, binding); err != nil {
		return err
	}
	return Supervisor(permit.InspectionStopSupervisor(), binding)
}

// Both kinds may carry the optional recorded queue; older permits use the derived group.
func validateInspectionQueuePermit(permit any, identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) error {
	group := protocol.InspectionGroup(identity.RootID)
	if scoped, ok := permit.(interface{ InspectionQueueGroup() string }); ok {
		group = scoped.InspectionQueueGroup()
	}
	if group != identity.Group() {
		return taskfault.ErrIdentityMismatch
	}
	return queueobservation.ValidateQueueBinding(identity, binding)
}

func ValidateConcurrent(configPath string, identity protocol.InspectionIdentity, launch protocol.Launch) error {
	if identity.Group() != "default" {
		return taskfault.ErrIdentityMismatch
	}
	stateRoot, private := supervisorroot.ForConfig(configPath)
	if !private {
		return protocol.ErrConfiguration
	}
	if stateRoot != launch.RootPath {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
