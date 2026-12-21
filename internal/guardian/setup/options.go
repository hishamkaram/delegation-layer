package setup

import (
	"context"
	"io"
	"os/exec"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// Owner is the consumer-owned part of taskdir's lifetime
// lease. The lease is acquired before the scope is created and retained until
// the guardian has finished all scope and record operations.
type Owner interface {
	Release() error
}

// Records contains only the durable lifetime record operations
// needed by the state machine. Guardian owns their ordering policy.
type Records interface {
	// lifetimeread.Reader lets replay resolve the complete closure through
	// the canonical resolver before refusing over durable evidence.
	lifetimeread.Reader
	RecordLifetimeIntentContext(context.Context, lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
	RecordLifetimeRegistrationContext(context.Context, lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
	RecordLifetimeWorkerContext(context.Context, lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error)
	RecordLifetimeWorkerWaitContext(context.Context, lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
	RecordLifetimeLaunchContext(context.Context, lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error)
	RecordLifetimeTerminationContext(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error)
	// LoadDurableLifetimeEvidenceContext reads every lifetime record and
	// proves the ones it read durable, so replay and recovery never act on a
	// record an earlier owner linked but did not make durable.
	LoadDurableLifetimeEvidenceContext(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error)
}

// Scope is deliberately narrower than lifetime.Scope's
// implementation. The guardian observes and terminates a scope; the worker
// configures its own provider commands through the existing wire client.
type Scope interface {
	Reference() lifetime.Ref
	BindOwnerProcess() error
	TrackOwnerProcess(processidentity.ProcessRef) error
	ObserveStarted(int) (launchidentity.LaunchRef, error)
	Terminate(context.Context, []launchidentity.LaunchRef) error
	EmptyContext(context.Context, []launchidentity.LaunchRef) (bool, error)
	PendingStartEmptyContext(context.Context) (bool, error)
	Release() error
	DestroyEmpty() error
}

// Options supplies identity, storage, and native boundaries for one guardian.
// New copies this configuration; runtime transition state belongs to Guardian.
// Nil primitive and clock hooks select the production implementations.
type Options struct {
	RootID          string
	TaskID          string
	OwnerKind       string
	Deadline        time.Time
	Unlimited       bool
	StartupDeadline time.Time

	Records            Records
	AcquireOwner       func(context.Context) (Owner, error)
	ReconcileOwned     func(context.Context) error
	Worker             *exec.Cmd
	Connection         io.ReadWriteCloser
	PlanFactory        func(string, string, string) (lifetimeplan.Plan, error)
	ScopeFactory       func(lifetimeplan.Plan) (Scope, error)
	BootID             func() (string, error)
	ObserveWorker      func(*exec.Cmd) (processidentity.ProcessRef, error)
	StartWorker        func(*exec.Cmd) error
	WaitWorker         func(*exec.Cmd) error
	AbortWorker        func(context.Context, processidentity.ProcessRef) error
	KillUnwaitedWorker func(*exec.Cmd) error
	// AwaitWorkerAbsent proves an observed worker absent by its exact identity.
	// It is used only when the worker's Wait failed before reaping it.
	AwaitWorkerAbsent func(context.Context, processidentity.ProcessRef) error
	// AwaitWorkerPIDVacant proves no live occupant remains at the started
	// PID when observation and Wait both failed without a reaped status.
	AwaitWorkerPIDVacant   func(context.Context, int) error
	WaitRecordRetry        func(context.Context) error
	TerminationRecordRetry func(context.Context) error
	FinalizationBackoff    func(context.Context, time.Duration) error
	CleanupTimeout         time.Duration
	Now                    func() time.Time
	UserStop               func() (bool, error)
	StopPoll               time.Duration
	// ReportStageCleanup receives a write attempt's stage cleanup failure.
	// The record itself may be durable, so the fault is reported, never
	// treated as a lifetime failure.
	ReportStageCleanup func(error)
}
