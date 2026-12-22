package pueue

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	DefaultObservationTimeout = 5 * time.Second
	// PrivateStatusObservationTimeout bounds a private status observation,
	// including generation leases and any already-running control command.
	PrivateStatusObservationTimeout = 30 * time.Second
	// RunnerCommandUpgradeTimeout bounds one complete queued-runner repair.
	RunnerCommandUpgradeTimeout = 30 * time.Second
)

var (
	ErrInfrastructureOwnerRequired = errors.New("pueue daemon infrastructure owner is required")
	ErrSubmissionUncertain         = errors.New("pueue task submission outcome is unknown")
	ErrEnqueueUncertain            = errors.New("pueue staged task enqueue outcome is unknown")
	ErrStagedCapability            = errors.New("pueue staged launch capability is unavailable")
	ErrCleanupAuthorization        = errors.New("successful supervisor cleanup authorization is unavailable")
	ErrMigrationAuthorization      = errors.New("private supervisor migration authorization is unavailable")
)

// Options controls caller observation and an optional explicit process context.
// Nil Resolution and Environment use current process control values at each
// fresh call; the default child environment is bounded to pueue's control
// variables. A nonnil Environment is passed through as supplied by the caller.
type Options struct {
	// ReportDiagnostic is invocation-owned telemetry. It may outlive a caller
	// while natural cleanup settles and must remain safe after its UI closes.
	// Nil keeps the finite CLI's existing standard logger.
	ReportDiagnostic func(error)
	// RuntimeClientExecutable is the installation resolver's selected transport.
	// It never changes the persisted generation binding or grants Start authority.
	// Empty retains an ordinary recorded installation; historical managed copies
	// require an explicit installed selection and are never executed implicitly.
	RuntimeClientExecutable string
	// PrivateTerminalEventRunner is the selected installed callback for a new
	// private generation. A live generation keeps its published callback string.
	PrivateTerminalEventRunner string
	// PrivateGenerationGuard is required for new private generation decisions.
	// Warm reads and exact durable publication replay require no grant.
	PrivateGenerationGuard PrivateGenerationGuard
	// CoordinatedUpgrade is set only for the verified coordinator holding
	// this installation's decision. An ordinary request has no such grant.
	CoordinatedUpgrade upgradestate.UpgradeOperationID
	// DaemonStartGuard is required whenever an operation starts a daemon.
	DaemonStartGuard DaemonStartGuard
	// DaemonWaitOwner optionally retains completion handles for resident shutdown.
	DaemonWaitOwner    DaemonWaitOwner
	ObservationTimeout time.Duration
	Resolution         *pathcontext.Context
	Environment        []string
	// WaitForPendingClose is selected by a resident application owner that must
	// join retained command/maintenance work before returning its admission slot
	// or lease. It reuses Close's natural completion boundary; ordinary finite
	// CLI observers keep asynchronous CloseAfterPending behavior by default.
	WaitForPendingClose bool
	// ControlOwnerExecutable is the delegate-run executable that owns a
	// supervisor control process after the invoking CLI stops observing it.
	// Empty keeps the in-process owner used by focused package tests and
	// explicitly embedded clients.
	ControlOwnerExecutable string
	// PrivateMaintenanceLauncher starts one delegate-run process to own already
	// persisted private queue maintenance after the invoking CLI exits. Empty
	// keeps the in-process owner used by focused package tests and embedders.
	PrivateMaintenanceLauncher func(context.Context, string, string, []string) error
	// PrivateMaintenanceEnvironment is the immutable launch snapshot selected
	// by composition. It is separate from the client's control environment.
	// Nil preserves standalone defaults; nonnil empty inherits nothing.
	PrivateMaintenanceEnvironment []string
	resolutionPinned              bool
	// SuccessfulCleanupAuthorizer is the application-owned policy gate for
	// exact private-supervisor cleanup. Pueue does not inspect Delegate task or
	// inspection schemas. An error whose every cause is a
	// cleanup.CandidateError is partial: the pass keeps the plan for the other
	// candidates, never removes the failed ones and reports the errors when it
	// ends. Any other error refuses the whole capture.
	SuccessfulCleanupAuthorizer func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error)
	// PrivateTerminalEvidencePreparer retains observations while the snapshot's
	// queue identity is protected. Authorization remains a separate read-only
	// application decision after that short mutation boundary is released.
	// An error whose every cause is a cleanup.CandidateError is partial: the
	// failed candidates take no further effect in the pass, which continues
	// for the others and reports the errors when it ends.
	PrivateTerminalEvidencePreparer func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error
	// PrivateTerminalCustodyReleaser is the application-owned custody owner for
	// one elected maintenance pass. It runs with neither queue identity nor the
	// generation lease held, so custody filesystem work never blocks lifecycle
	// transitions or submissions: once per full-recovery generation before the
	// queue is observed, and after each capture before removal reacquires both.
	// It grants no removal authority. Its fault fails the attempt without
	// withholding rows the application authorizer still approves, except a
	// cleanup.CandidateError joined into it: that candidate takes no further
	// effect in the pass, which reports the error when it ends. Inline queue
	// cleanup by other consumers never calls it. Nil skips custody release.
	PrivateTerminalCustodyReleaser func(context.Context, string, supervisorref.SupervisorRef, PrivateTerminalCustodyScope) error
	// PrivateMigrationAuthorizer is the application-owned policy gate for
	// stopping a private supervisor. Pueue supplies an immutable queue snapshot;
	// it does not inspect Delegate task or inspection schemas.
	PrivateMigrationAuthorizer func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error
	// PrivateRuntimeRestartAuthorizer validates the operation's original/current
	// startup authority and root-wide task/auxiliary quiescence. It is mandatory
	// for runtime restart; the row-based migration policy is not a fallback.
	PrivateRuntimeRestartAuthorizer func(context.Context, string, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef, []queuestatus.Job) error
	// PrivateRuntimeRestartSuccessorAuthorizer is infrastructure's mandatory
	// read-only proof of the exact selected successor, outside provenance and
	// original owner closure. It runs before successor acceptance, separately
	// from the real observed Start guard, which repeats those checks at Start.
	PrivateRuntimeRestartSuccessorAuthorizer func(context.Context, string, restartstate.RuntimeRestartReference, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef) error
	// PrivateRuntimeRestartRetirementAuthorizer proves exact closure of the
	// retained failed successor before its daemon may be retired. Under the
	// actual bootstrap EX and current generation guard, infrastructure validates
	// original, retiring and replacement startup identities, context and boot.
	// This grants no queue/quiescence authority; the ordinary restart authorizer
	// must separately approve the fresh complete snapshot. Nil refuses retirement.
	PrivateRuntimeRestartRetirementAuthorizer func(context.Context, string, restartstate.RuntimeRestartReference, restartstate.RuntimeRestartReference, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef) error
	// Observer is an optional finite, concurrency-safe acceptance recorder.
	// It receives copied values and must not block process ownership.
	Observer func(protocol.CommandEvent)
	// processObserver is a deterministic test seam for read-only process
	// incarnation inspection. Production always uses the native observer.
	processObserver func(int) (processid.Observation, error)
	// taskObservationEntryObserver is a deterministic test seam for proving
	// that independent callers overlap one private task-status snapshot.
	taskObservationEntryObserver func()
	// queueWriterWaitObserver is a deterministic test seam for proving that a
	// queue identity reader reached its wait on an active writer intent. It
	// only reports that decision and must not block.
	queueWriterWaitObserver func()
	// queueWriterFinishObserver is a deterministic test seam for failing the
	// deferred finish of a queue writer intent. Its error joins the finish
	// result; nil, as in production, leaves the finish unchanged.
	queueWriterFinishObserver func() error
	// pendingCloseObserver is a deterministic test seam reporting resident
	// close entry with a retained command. It must not block ownership.
	pendingCloseObserver func()
}
