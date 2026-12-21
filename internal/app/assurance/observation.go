package assurance

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const Feature = "task-lifetime-assurance-v1"

// State distinguishes a recorded runtime backend from a
// task with no published lifetime registration. It is not execution closure.
type State string

const (
	Registered   State = "registered"
	Unregistered State = "unregistered"
)

// Backend identifies the backend selected by the task's guardian.
type Backend string

const (
	CgroupV2     Backend = "cgroup-v2"
	ProcessGroup Backend = "process-group"
)

// Level names that recorded backend's containment guarantee.
type Level string

const (
	Exact       Level = "exact"
	Cooperative Level = "cooperative"
)

// Observation projects the actual immutable registration.
// Guardian owns that record; this diagnostic neither selects a backend nor
// infers process termination from it. Native scope identifiers stay private.
type Observation struct {
	Feature            string  `json:"feature"`
	State              State   `json:"state"`
	Backend            Backend `json:"backend,omitempty"`
	Assurance          Level   `json:"assurance,omitempty"`
	RegistrationSHA256 string  `json:"registration_sha256,omitempty"`
}

func Optional(include bool, evidence lifetimeclosure.LifetimeEvidence) (*Observation, error) {
	if !include {
		return nil, nil
	}
	return Describe(evidence)
}

func Describe(evidence lifetimeclosure.LifetimeEvidence) (*Observation, error) {
	if _, err := lifetimeclosure.ResolveLifetimeClosure(evidence); err != nil {
		return nil, err
	}
	observation := &Observation{Feature: Feature, State: Unregistered}
	registration := evidence.Registration
	if registration == nil {
		return observation, nil
	}
	switch registration.ScopeKind {
	case lifetimerecord.LifetimeScopeCgroupV2:
		observation.Backend, observation.Assurance = CgroupV2, Exact
	case lifetimerecord.LifetimeScopeProcessGroup:
		observation.Backend, observation.Assurance = ProcessGroup, Cooperative
	default:
		return nil, taskfault.ErrIdentityMismatch
	}
	data, err := controlrecord.MarshalCanonical(registration)
	if err != nil {
		return nil, err
	}
	observation.State = Registered
	observation.RegistrationSHA256 = taskdigest.ComputeSHA256(data)
	return observation, nil
}
