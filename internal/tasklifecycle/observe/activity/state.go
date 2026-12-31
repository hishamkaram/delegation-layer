// Package activity says in one word what a task is doing now. The state is
// derived from task records on every read and is never saved.
package activity

import (
	"slices"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

// Name is the state shown to a person. Its values are public.
type Name string

const (
	Queued        Name = "queued"
	Starting      Name = "starting"
	Working       Name = "working"
	WaitingForYou Name = "waiting_for_you"
	Finishing     Name = "finishing"
	Ended         Name = "ended"
	Unknown       Name = "unknown"
)

// Names lists every state in lifecycle order.
func Names() []Name {
	return []Name{Queued, Starting, Working, WaitingForYou, Finishing, Ended, Unknown}
}

// Reason explains a state that its name alone does not. Its values are public.
type Reason string

const (
	// Finishing.
	StopRequested   Reason = "stop_requested"
	CollectRequired Reason = "collect_required"

	// Ended without a final result.
	TimedOut              Reason = "timed_out"
	IdleTimedOut          Reason = "idle_timed_out"
	Cancelled             Reason = "cancelled"
	CancelledBeforeLaunch Reason = "cancelled_before_launch"
	Interrupted           Reason = "interrupted"

	// Unknown.
	RecordsUnreadable       Reason = "records_unreadable"
	AdministrativelySettled Reason = "administratively_settled"
	RunnerGone              Reason = "runner_gone"
	QueueUnconfirmed        Reason = "queue_unconfirmed"
	NotSubmitted            Reason = "not_submitted"
	NotReported             Reason = "not_reported"
)

// State is what a task is doing now. LastOutputAt is set only for Unknown,
// where it is the last sign of life; it never proves that the task runs.
// Detail is set only by package workingdetail: one line about the newest command
// or text of a Working task, or the newest warning of a Starting one. It is help
// for a person, not evidence.
type State struct {
	Name         Name   `json:"state"`
	Reason       Reason `json:"reason,omitempty"`
	LastOutputAt string `json:"last_output_at,omitempty"`
	Detail       string `json:"detail,omitempty"`
}

// RunnerActive reports whether the task's runner may still write records.
func (s State) RunnerActive() bool {
	return s.Name != Ended && s.Name != Unknown && s.Reason != CollectRequired
}

// Facts are validated task records, read together by Read.
type Facts struct {
	Evidence taskfacts.TaskEvidence
	Passive  readiness.PassiveTaskObservation
	// RunnerGone means the provider launch was recorded and no runner holds it.
	RunnerGone bool
	// Interaction is nil for a task that cannot ask questions.
	Interaction *taskinteraction.InteractionState
	// Unreadable means a record above is missing because reading it failed.
	Unreadable bool
}

// Resolve picks the first state the facts prove, strongest proof first.
func Resolve(facts Facts) State {
	inspection := facts.Evidence.Inspection
	if inspection != nil && inspection.Outcome != nil {
		return State{Name: Ended}
	}
	if facts.Unreadable || inspection == nil {
		return State{Name: Unknown, Reason: RecordsUnreadable}
	}
	if state, settled := resolveClosed(facts); settled {
		return state
	}
	stopped := len(facts.Evidence.Stops) > 0
	switch {
	case facts.RunnerGone:
		return State{Name: Unknown, Reason: RunnerGone}
	case stopped:
		return State{Name: Finishing, Reason: StopRequested}
	case facts.Interaction != nil && facts.Interaction.Closed:
		return State{Name: Finishing}
	case interactionview.InteractionWaiting(facts.Interaction):
		return State{Name: WaitingForYou}
	}
	return resolveProgress(facts)
}

// resolveClosed handles a provider that is proven done, with or without a seal.
func resolveClosed(facts Facts) (State, bool) {
	switch facts.Passive.Readiness {
	case readiness.PassiveCollectRequired:
		return State{Name: Finishing, Reason: CollectRequired}, true
	case readiness.PassiveClosedWithoutOutcome:
		return State{Name: Ended, Reason: endReason(facts.Evidence)}, true
	case readiness.PassiveNeverStarted:
		return State{Name: Ended, Reason: CancelledBeforeLaunch}, true
	case readiness.PassivePending, readiness.PassivePublished:
	}
	if facts.Evidence.Seal != nil {
		if len(facts.Evidence.Stops) > 0 {
			return State{Name: Finishing, Reason: StopRequested}, true
		}
		return State{Name: Finishing}, true
	}
	if facts.Passive.StopWatching {
		return State{Name: Unknown, Reason: AdministrativelySettled}, true
	}
	return State{}, false
}

func resolveProgress(facts Facts) State {
	evidence := facts.Evidence
	switch {
	case evidence.Started != nil && (facts.Interaction == nil || facts.Interaction.TurnID != ""):
		return State{Name: Working}
	case evidence.Inspection.StartExists || evidence.Started != nil:
		return State{Name: Starting}
	case evidence.Submission != nil && evidence.Receipt != nil:
		return State{Name: Queued}
	case evidence.Submission != nil:
		return State{Name: Unknown, Reason: QueueUnconfirmed}
	}
	return State{Name: Unknown, Reason: NotSubmitted}
}

// endReason names why a task ended without a final result. The recorded
// termination decides; stop requests explain a task that has none.
func endReason(evidence taskfacts.TaskEvidence) Reason {
	causes := make([]string, 0, len(evidence.Stops)+1)
	if termination := evidence.Lifetime.Termination; termination != nil {
		causes = append(causes, termination.Cause)
	}
	for _, stop := range evidence.Stops {
		causes = append(causes, stop.Request.Cause)
	}
	for _, cause := range causes {
		switch cause {
		case lifetimerecord.LifetimeTerminationBudget:
			return TimedOut
		case silencepolicy.StopCauseOutputSilence:
			return IdleTimedOut
		case lifetimerecord.LifetimeTerminationRequested, stoprecord.StopCauseUser:
			return Cancelled
		}
	}
	return Interrupted
}

// Known reports whether a state received from elsewhere is one of ours.
func (state State) Known() bool { return slices.Contains(Names(), state.Name) }
