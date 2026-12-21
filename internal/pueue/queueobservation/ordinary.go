package queueobservation

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Observation is positive only when exactly one row matches the complete binding.
// Ended describes the supervised job, never all descendants or a task outcome.
type Observation struct {
	Matched       bool
	State         protocol.State
	Group         string
	Identity      protocol.Identity
	Binding       supervisorref.SupervisorRef
	NumericTaskID int64
	Pending       *transport.Pending
}

func Validate(i protocol.Identity) error {
	for _, err := range []error{recordid.ValidateRootID(i.RootID), recordid.ValidateTaskID(i.TaskID), taskdigest.ValidateSHA256(i.SpecSHA256), taskdigest.ValidateSHA256(i.MetaSHA256)} {
		if err != nil {
			return err
		}
	}
	if i.NumericTaskID != nil && *i.NumericTaskID < 0 {
		return protocol.ErrUnknown
	}
	return nil
}

func Match(jobs []queuestatus.Job, identity protocol.Identity, binding supervisorref.SupervisorRef) (Observation, error) {
	observation, _, err := MatchLabelRows(jobs, identity, binding)
	return observation, err
}

func MatchLabelRows(jobs []queuestatus.Job, identity protocol.Identity, binding supervisorref.SupervisorRef) (Observation, int, error) {
	identity = Snapshot(identity)
	result := Observation{State: protocol.StateUnknown, Identity: identity, Binding: binding}
	matches := 0
	for _, job := range jobs {
		if job.Label == nil || *job.Label != identity.Label() {
			continue
		}
		matches++
		result.NumericTaskID, result.State, result.Group = job.ID, job.State, job.Group
	}
	if matches != 1 || (identity.NumericTaskID != nil && *identity.NumericTaskID != result.NumericTaskID) {
		result.State = protocol.StateUnknown
		return result, matches, protocol.ErrUnknown
	}
	result.Matched = true
	return result, matches, nil
}

func Snapshot(identity protocol.Identity) protocol.Identity {
	if identity.NumericTaskID != nil {
		id := *identity.NumericTaskID
		identity.NumericTaskID = &id
	}
	return identity
}

// Receipt constructs a record only from a positive full-binding observation.
func (o Observation) Receipt() (*supervisorreceipt.SupervisorReceipt, error) {
	if !o.Matched || o.NumericTaskID < 0 {
		return nil, protocol.ErrUnknown
	}
	if err := Validate(o.Identity); err != nil {
		return nil, err
	}
	if err := supervisorref.ValidateFreshSupervisorRef(o.Binding); err != nil {
		return nil, err
	}
	return &supervisorreceipt.SupervisorReceipt{
		SchemaVersion: task.SchemaVersion, RootID: o.Identity.RootID, TaskID: o.Identity.TaskID,
		SpecSHA256: o.Identity.SpecSHA256, MetaSHA256: o.Identity.MetaSHA256,
		NumericTaskID: o.NumericTaskID, Label: o.Identity.Label(),
		ConfigDigest: o.Binding.ConfigDigest, ConfigPath: o.Binding.ConfigPath,
		Endpoint: o.Binding.Endpoint, ObservedVersion: o.Binding.ObservedVersion,
		ClientExecutable: o.Binding.ClientExecutable, ClientSHA256: o.Binding.ClientSHA256,
		DaemonExecutable: o.Binding.DaemonExecutable, DaemonSHA256: o.Binding.DaemonSHA256,
		ExecutableIdentity: o.Binding.ExecutableIdentity,
		ResolutionOS:       o.Binding.ResolutionOS, ResolutionHome: o.Binding.ResolutionHome,
		ResolutionDataLocal: o.Binding.ResolutionDataLocal, ResolutionConfig: o.Binding.ResolutionConfig,
		ResolutionRuntime: o.Binding.ResolutionRuntime, ResolutionUsername: o.Binding.ResolutionUsername,
		ResolutionCwd:        o.Binding.ResolutionCwd,
		ResolvedConfigSHA256: o.Binding.ResolvedConfigSHA256,
	}, nil
}
