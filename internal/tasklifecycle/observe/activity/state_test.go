package activity

import (
	"testing"

	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

type edit func(*Facts)

func submitted(f *Facts) { f.Evidence.Submission = &tasksubmit.SubmitRecord{} }
func accepted(f *Facts)  { f.Evidence.Receipt = &supervisorreceipt.SupervisorReceipt{} }
func launched(f *Facts)  { f.Evidence.Inspection.StartExists = true }
func started(f *Facts)   { f.Evidence.Started = &startedrecord.ProviderStartedRecord{} }
func sealed(f *Facts)    { f.Evidence.Seal = &exitrecord.ProviderExitRecord{} }
func published(f *Facts) { f.Evidence.Inspection.Outcome = &taskoutcome.OutcomeRecord{} }
func lost(f *Facts)      { f.RunnerGone = true }
func unreadable(f *Facts) {
	f.Unreadable = true
}

func stop(cause string) edit {
	return func(f *Facts) {
		f.Evidence.Stops = append(f.Evidence.Stops, taskfacts.StopRecord{Request: &stoprecord.StopRequestRecord{Cause: cause}})
	}
}

func terminated(cause string) edit {
	return func(f *Facts) {
		f.Evidence.Lifetime.Termination = &lifetimerecord.LifetimeTerminationRecord{Cause: cause}
		f.Passive.Readiness = readiness.PassiveClosedWithoutOutcome
	}
}

func proven(value readiness.PassiveReadiness) edit {
	return func(f *Facts) { f.Passive.Readiness = value }
}

func settled(f *Facts) {
	f.Passive.StopWatching, f.Passive.OperatorDisposition = true, &taskdisposition.OperatorDispositionRecord{}
}

func interactive(state taskinteraction.InteractionState) edit {
	return func(f *Facts) { f.Interaction = &state }
}

func TestResolveNamesOneStateForEveryCombinationOfRecords(t *testing.T) {
	question := []taskinteraction.InteractionRequest{{ID: "question"}}
	asking := interactive(taskinteraction.InteractionState{TurnID: "turn", PendingRequests: question})
	running := []edit{submitted, accepted, launched, started}
	with := func(base []edit, more ...edit) []edit { return append(append([]edit{}, base...), more...) }
	for _, test := range []struct {
		name  string
		facts []edit
		want  State
	}{
		{"nothing submitted", nil, State{Name: Unknown, Reason: NotSubmitted}},
		{"submission without a queue receipt", []edit{submitted}, State{Name: Unknown, Reason: QueueUnconfirmed}},
		{"in the queue", []edit{submitted, accepted}, State{Name: Queued}},
		{"launch recorded", []edit{submitted, accepted, launched}, State{Name: Starting}},
		{"interactive provider before its first turn", with(running, interactive(taskinteraction.InteractionState{})), State{Name: Starting}},
		{"provider running", running, State{Name: Working}},
		{"interactive provider in its turn", with(running, interactive(taskinteraction.InteractionState{TurnID: "turn"})), State{Name: Working}},
		{"open question", with(running, asking), State{Name: WaitingForYou}},
		{"turn closed before the seal", with(running, interactive(taskinteraction.InteractionState{TurnID: "turn", Closed: true})), State{Name: Finishing}},
		{"sealed", with(running, sealed), State{Name: Finishing}},
		{"sealed and closed, never published", with(running, sealed, proven(readiness.PassiveCollectRequired)), State{Name: Finishing, Reason: CollectRequired}},
		{"published", with(running, sealed, published, proven(readiness.PassivePublished)), State{Name: Ended}},

		{"stop requested while running", with(running, stop(stoprecord.StopCauseUser)), State{Name: Finishing, Reason: StopRequested}},
		{"stop requested while a question is open", with(running, asking, stop("budget")), State{Name: Finishing, Reason: StopRequested}},
		{"stop requested in the queue, not yet proven", []edit{submitted, accepted, stop(stoprecord.StopCauseUser)}, State{Name: Finishing, Reason: StopRequested}},
		{"stopped provider sealed", with(running, sealed, stop("budget")), State{Name: Finishing, Reason: StopRequested}},
		{"stop raced a published outcome", with(running, stop("budget"), sealed, published), State{Name: Ended}},

		{"time limit without a result", with(running, stop("budget"), terminated(lifetimerecord.LifetimeTerminationBudget)), State{Name: Ended, Reason: TimedOut}},
		{"silence limit without a result", with(running, terminated(silencepolicy.StopCauseOutputSilence)), State{Name: Ended, Reason: IdleTimedOut}},
		{"cancelled without a result", with(running, terminated(lifetimerecord.LifetimeTerminationRequested)), State{Name: Ended, Reason: Cancelled}},
		{"recovery finished a time limit", with(running, stop("budget"), terminated(lifetimerecord.LifetimeTerminationRecovery)), State{Name: Ended, Reason: TimedOut}},
		{"computer restarted", with(running, terminated(lifetimerecord.LifetimeTerminationPreviousBoot)), State{Name: Ended, Reason: Interrupted}},
		{"cancelled before launch", []edit{submitted, accepted, stop(stoprecord.StopCauseUser), proven(readiness.PassiveNeverStarted)}, State{Name: Ended, Reason: CancelledBeforeLaunch}},

		{"runner lost while working", with(running, lost), State{Name: Unknown, Reason: RunnerGone}},
		{"runner lost with a question open", with(running, asking, lost), State{Name: Unknown, Reason: RunnerGone}},
		{"runner lost after a stop request", with(running, stop("budget"), lost), State{Name: Unknown, Reason: RunnerGone}},
		{"runner let go after sealing", with(running, sealed, lost), State{Name: Finishing}},
		{"settled by an operator", with(running, settled, lost), State{Name: Unknown, Reason: AdministrativelySettled}},

		{"damaged record beside a published outcome", with(running, published, unreadable), State{Name: Ended}},
		{"damaged record beside a seal", with(running, sealed, unreadable), State{Name: Unknown, Reason: RecordsUnreadable}},
		{"damaged record while a question is open", with(running, asking, unreadable), State{Name: Unknown, Reason: RecordsUnreadable}},
		{"inspection missing", with(running, func(f *Facts) { f.Evidence.Inspection = nil }), State{Name: Unknown, Reason: RecordsUnreadable}},
	} {
		t.Run(test.name, func(t *testing.T) {
			facts := Facts{Evidence: taskfacts.TaskEvidence{Exists: true, Inspection: &taskfacts.TaskInspection{}}}
			facts.Passive.Readiness = readiness.PassivePending
			for _, apply := range test.facts {
				apply(&facts)
			}
			if got := Resolve(facts); got != test.want {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}
