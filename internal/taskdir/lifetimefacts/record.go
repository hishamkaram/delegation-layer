package lifetimefacts

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
)

type (
	LifetimeIntentFacts struct {
		ScopeKind string
		Assurance string
		ScopePlan string
		BootID    string
		Deadline  time.Time
	}

	LifetimeRegistrationFacts struct {
		ScopeKind string
		Assurance string
		ScopeID   string
		BootID    string
		Deadline  time.Time

		// CustodyPlacement is optional; writers persist their own snapshot.
		CustodyPlacement *lifetimeplacement.LifetimeCustodyPlacement
	}

	LifetimeLaunchFacts struct {
		Sequence     uint64
		PID          int
		ProcessStart string
		PGID         int
	}

	LifetimeWorkerFacts struct {
		PID          int
		ProcessStart string
		BootID       string
	}

	LifetimeWorkerWaitFacts struct {
		WorkerSHA256 string
		ChildPID     int
		Result       lifetimerecord.LifetimeWorkerWaitResult
		ExitCode     *int
		ObservedAt   time.Time
	}
)

// Owner is the immutable identity carried by a plan and its registration.
type Owner struct {
	RootID string
	TaskID string
	Kind   string
	SHA256 string
}

// Registration binds later records to a specific registered scope.
type Registration struct {
	RootID string
	TaskID string
	SHA256 string
}

func (facts LifetimeIntentFacts) Record(owner Owner, deadline, createdAt string) lifetimerecord.LifetimeIntentRecord {
	return lifetimerecord.LifetimeIntentRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        owner.RootID,
		TaskID:        owner.TaskID,
		OwnerKind:     owner.Kind,
		OwnerSHA256:   owner.SHA256,
		ScopeKind:     facts.ScopeKind,
		Assurance:     facts.Assurance,
		ScopePlan:     facts.ScopePlan,
		BootID:        facts.BootID,
		Deadline:      deadline,
		CreatedAt:     createdAt,
	}
}

func (facts LifetimeRegistrationFacts) Record(owner Owner, deadline, createdAt string) lifetimerecord.LifetimeRegistrationRecord {
	return lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        owner.RootID,
		TaskID:        owner.TaskID,
		OwnerKind:     owner.Kind,
		OwnerSHA256:   owner.SHA256,
		ScopeKind:     facts.ScopeKind,
		Assurance:     facts.Assurance,
		ScopeID:       facts.ScopeID,
		BootID:        facts.BootID,
		Deadline:      deadline,
		CreatedAt:     createdAt,
	}
}

func (facts LifetimeLaunchFacts) Record(registration Registration, at string) lifetimerecord.LifetimeLaunchRecord {
	return lifetimerecord.LifetimeLaunchRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             registration.RootID,
		TaskID:             registration.TaskID,
		RegistrationSHA256: registration.SHA256,
		Sequence:           facts.Sequence,
		PID:                facts.PID,
		ProcessStart:       facts.ProcessStart,
		PGID:               facts.PGID,
		StartedAt:          at,
	}
}

func (facts LifetimeWorkerFacts) Record(registration Registration, at string) lifetimerecord.LifetimeWorkerRecord {
	return lifetimerecord.LifetimeWorkerRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             registration.RootID,
		TaskID:             registration.TaskID,
		RegistrationSHA256: registration.SHA256,
		PID:                facts.PID,
		ProcessStart:       facts.ProcessStart,
		BootID:             facts.BootID,
		StartedAt:          at,
	}
}

func (facts LifetimeWorkerWaitFacts) Record(registration Registration, at string) lifetimerecord.LifetimeWorkerWaitRecord {
	return lifetimerecord.LifetimeWorkerWaitRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             registration.RootID,
		TaskID:             registration.TaskID,
		RegistrationSHA256: registration.SHA256,
		WorkerSHA256:       facts.WorkerSHA256,
		ChildPID:           facts.ChildPID,
		Result:             facts.Result,
		ExitCode:           facts.ExitCode,
		ObservedAt:         at,
	}
}

func Termination(registration Registration, launchCount uint64, launchSetDigest, cause, at string) lifetimerecord.LifetimeTerminationRecord {
	return lifetimerecord.LifetimeTerminationRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             registration.RootID,
		TaskID:             registration.TaskID,
		RegistrationSHA256: registration.SHA256,
		LaunchCount:        launchCount,
		LaunchSetSHA256:    launchSetDigest,
		Cause:              cause,
		ScopeEmpty:         true,
		ObservedAt:         at,
	}
}
