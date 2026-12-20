package binding

import (
	"errors"
	"os"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type BindingRelation string

const (
	BindingCurrent        BindingRelation = "current"
	BindingDifferent      BindingRelation = "different"
	BindingUnknown        BindingRelation = "unknown"
	BindingNotInitialized BindingRelation = "not_initialized"
)

type Availability string

const (
	AvailabilityPresent Availability = "present"
	AvailabilityMissing Availability = "missing"
	AvailabilityUnknown Availability = "unknown"
)

type BindingScope string

const (
	BindingRuntimeSelected BindingScope = "runtime_selected"
	BindingLoadedBundle    BindingScope = "loaded_bundle"
)

// BindingObservation compares current path metadata with recorded provenance.
// Even relation=current does not verify executing bytes or a live generation.
// Paths and raw errors deliberately remain outside this public control value.
type BindingObservation struct {
	Scope        BindingScope           `json:"scope"`
	Verification string                 `json:"verification"`
	Relation     BindingRelation        `json:"relation"`
	Client       RoleBindingObservation `json:"client"`
	Daemon       RoleBindingObservation `json:"daemon"`
}
type RoleBindingObservation struct {
	Relation             BindingRelation `json:"relation"`
	SelectedAvailability Availability    `json:"selected_availability"`
	RecordedAvailability Availability    `json:"recorded_availability"`
}

// ObserveSupervisorBinding performs no execution or state mutation. A nil
// recorded reference is confirmed binding absence only when recordErr is nil.
func ObserveSupervisorBinding(scope BindingScope, selected installation.SupervisorPairMetadata, recorded *supervisorref.SupervisorRef, recordErr error) BindingObservation {
	observation := BindingObservation{Scope: scope, Verification: "filesystem_metadata", Relation: BindingUnknown}
	observation.Client = compareBindingRole(selected.Client, "", "pueue")
	observation.Daemon = compareBindingRole(selected.Daemon, "", "pueued")
	if recordErr != nil {
		return observation
	}
	if recorded == nil {
		observation.Relation = BindingNotInitialized
		return observation
	}
	observation.Client = compareBindingRole(selected.Client, recorded.ClientExecutable, "pueue")
	observation.Daemon = compareBindingRole(selected.Daemon, recorded.DaemonExecutable, "pueued")
	if selected.SelectionError != nil || observation.Client.Relation == BindingUnknown || observation.Daemon.Relation == BindingUnknown {
		return observation
	}
	observation.Relation = BindingCurrent
	if observation.Client.Relation == BindingDifferent || observation.Daemon.Relation == BindingDifferent {
		observation.Relation = BindingDifferent
	}
	return observation
}

func compareBindingRole(selected installrole.BundleRole, recorded, name string) RoleBindingObservation {
	result := RoleBindingObservation{Relation: BindingUnknown, SelectedAvailability: roleAvailability(selected), RecordedAvailability: AvailabilityUnknown}
	if recorded == "" {
		return result
	}
	saved := installrole.ObserveBindingRole(recorded, name)
	result.RecordedAvailability = roleAvailability(saved)
	if result.SelectedAvailability != AvailabilityPresent || result.RecordedAvailability != AvailabilityPresent {
		return result
	}
	current, err := installrole.ResolveSupervisorExecutable(selected.Path, name)
	if err != nil {
		result.SelectedAvailability = roleAvailability(installrole.BundleRole{Path: selected.Path, Err: err})
		return result
	}
	result.Relation = BindingCurrent
	if current != saved.Path {
		result.Relation = BindingDifferent
	}
	return result
}

func roleAvailability(role installrole.BundleRole) Availability {
	if role.Path == "" {
		return AvailabilityUnknown
	}
	if role.Err == nil {
		return AvailabilityPresent
	}
	absent := prooferr.DecisionIs(role.Err, os.ErrNotExist) && prooferr.AllErrorCauses(role.Err, func(cause error) bool {
		return prooferr.DecisionIs(cause, os.ErrNotExist) || errors.Is(cause, queueprotocol.ErrConfiguration)
	})
	if absent {
		return AvailabilityMissing
	}
	return AvailabilityUnknown
}

// HandoffAdvised is advisory metadata only. Missing published files do not
// establish daemon death; an explicit owner handoff still validates live state.
func (o BindingObservation) HandoffAdvised() bool {
	if o.Client.SelectedAvailability != AvailabilityPresent || o.Daemon.SelectedAvailability != AvailabilityPresent {
		return false
	}
	return o.Relation == BindingDifferent || o.Client.RecordedAvailability == AvailabilityMissing || o.Daemon.RecordedAvailability == AvailabilityMissing
}
