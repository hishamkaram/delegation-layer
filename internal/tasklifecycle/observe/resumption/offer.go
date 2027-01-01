package resumption

import (
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

// ContinuationCause names the durable fact that ended a provider turn without
// an authoritative outcome and is the observed task status.
type ContinuationCause string

const (
	// ContinuationTimedOut is a terminated budget stop, or a canonical closed
	// lifetime whose validated termination cause is the budget.
	ContinuationTimedOut     ContinuationCause = "timed_out"
	ContinuationIdleTimedOut ContinuationCause = "idle_timed_out"
	// ContinuationInterrupted is a canonical closed native lifetime with no
	// seal or outcome, for example after a machine reboot. It proves that the
	// old scope ended, not provider success or publication.
	ContinuationInterrupted ContinuationCause = "interrupted"
)

// ContinuationOffer explains an observed timeout or interruption. The caller
// formats its own command from the retained runner and supervisor coordinates.
type ContinuationOffer struct {
	Cause         ContinuationCause
	Resumable     bool
	Mode          string
	PredecessorID string
	SessionSource sessionref.ContinuationSessionSource
	Reason        string
	CommandRunner string
	Supervisor    *supervisorref.SupervisorRef
	// Cancelled is derived from a validated durable user stop. It does not
	// change Cause; it lets a presentation edge say the task was cancelled.
	Cancelled bool
}

func TimeoutContinuation(req *taskspec.TaskRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog, source sessionref.ContinuationSessionSource, runner, commandRunner string, supervisor *supervisorref.SupervisorRef, runnerReleased, launchStateRecorded bool) *ContinuationOffer {
	launch := Launch{runner: runner, commandRunner: commandRunner, supervisor: supervisor, stateRecorded: launchStateRecorded}
	return launch.Timeout(req, records, catalog, source, runnerReleased)
}

func (launch Launch) Timeout(req *taskspec.TaskRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog, source sessionref.ContinuationSessionSource, runnerReleased bool) *ContinuationOffer {
	if req == nil || !HasTerminatedBudgetStop(records) {
		return nil
	}
	return Build(req, catalog, Facts{Cause: TimeoutCause(records), Source: source, Launch: launch, RunnerReleased: runnerReleased})
}

// Launch holds the retained coordinates a successor launch needs.
type Launch struct {
	runner, commandRunner string
	supervisor            *supervisorref.SupervisorRef
	stateRecorded         bool
}

// RunnerActive is the only reason against an offer that passes by itself.
const RunnerActive = "runner lease is still active"

// Facts are the observed facts behind one automatic offer.
// An empty source means no provider session reference is available.
type Facts struct {
	Cause          ContinuationCause
	Source         sessionref.ContinuationSessionSource
	Launch         Launch
	RunnerReleased bool
}

// Build is the single resumability policy for timed-out and
// interrupted turns. It decides guidance only; continue re-proves handoff.
func Build(req *taskspec.TaskRecord, catalog commonprovider.Catalog, facts Facts) *ContinuationOffer {
	mode := providercontract.ContinuationUnsupported
	if registration, err := catalog.Lookup(req.Provider); err == nil {
		mode = registration.Description.Continuation
	}
	resumable, reason := continuationEligibility(mode, facts)
	offer := &ContinuationOffer{
		Cause: facts.Cause, Resumable: resumable, Mode: string(mode),
		PredecessorID: req.TaskID, SessionSource: facts.Source, Reason: reason,
	}
	if resumable {
		offer.CommandRunner, offer.Supervisor = facts.Launch.commandRunner, facts.Launch.supervisor
	}
	return offer
}

// WithUserCancellation suppresses automatic resume guidance after a validated
// user stop. An explicit later continue still proves closure and the session.
func WithUserCancellation(offer ContinuationOffer) *ContinuationOffer {
	offer.Resumable, offer.CommandRunner, offer.Supervisor, offer.Cancelled = false, "", nil, true
	offer.Reason = "task was cancelled by the user"
	return &offer
}

func TimeoutCause(records []taskfacts.StopRecord) ContinuationCause {
	for _, record := range records {
		if record.Request != nil && record.Request.Cause == silencepolicy.StopCauseOutputSilence && record.Observation != nil && record.Observation.Terminated {
			return ContinuationIdleTimedOut
		}
	}
	return ContinuationTimedOut
}

func HasTerminatedBudgetStop(records []taskfacts.StopRecord) bool {
	for _, record := range records {
		if record.Request != nil && silencepolicy.IsDeadlineStopCause(record.Request.Cause) && record.Observation != nil && record.Observation.Terminated {
			return true
		}
	}
	return false
}

func continuationEligibility(mode providercontract.ContinuationMode, facts Facts) (bool, string) {
	switch mode {
	case providercontract.ContinuationUnsupported:
		return false, "provider does not advertise continuation"
	case providercontract.ContinuationCheckpoint:
		return false, "checkpoint continuation is not implemented"
	case providercontract.ContinuationNative:
		if facts.Source == "" {
			return false, "provider session identity is unavailable"
		}
		if !facts.Launch.stateRecorded {
			return false, "launch environment is unavailable for this task"
		}
		if facts.Launch.runner == "" {
			return false, "runner executable is unavailable for this task"
		}
		if !facts.RunnerReleased {
			return false, RunnerActive
		}
		return true, ""
	}
	return false, ""
}

func TimeoutContinuationCommandRunner(meta *taskmeta.MetaRecord, ownership string) string {
	if meta == nil || ownership == taskmeta.RunnerOwnershipManaged {
		return ""
	}
	return meta.RunnerExecutable
}

// ClosureCause distinguishes budget and output silence timeouts
// from other interruptions.
func ClosureCause(cause string) ContinuationCause {
	if cause == silencepolicy.StopCauseOutputSilence {
		return ContinuationIdleTimedOut
	}
	if cause == lifetimerecord.LifetimeTerminationBudget {
		return ContinuationTimedOut
	}
	return ContinuationInterrupted
}

func SavedLaunch(meta *taskmeta.MetaRecord, ownership string) Launch {
	supervisor := meta.SupervisorConfig
	return Launch{
		runner: meta.RunnerExecutable, commandRunner: TimeoutContinuationCommandRunner(meta, ownership),
		supervisor: &supervisor, stateRecorded: meta.EnvironmentRecorded || len(meta.Environment) > 0,
	}
}

// RequireCollection suppresses automatic resume when a sealed turn still needs collection.
func (offer *ContinuationOffer) RequireCollection() {
	offer.Resumable = false
	offer.CommandRunner = ""
	offer.Supervisor = nil
	offer.Reason = "sealed turn must be collected first"
}
