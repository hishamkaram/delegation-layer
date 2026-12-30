package ending

import (
	"testing"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

func TestDecideForEveryStateAndReason(t *testing.T) {
	sealed := &taskfacts.TaskInspection{SealExists: true}
	published := &taskfacts.TaskInspection{SealExists: true, Outcome: &taskoutcome.OutcomeRecord{}}
	for _, test := range []struct {
		name       string
		state      activity.State
		inspection *taskfacts.TaskInspection
		want       Decision
	}{
		{"queued", activity.State{Name: activity.Queued}, nil, Watch},
		{"starting", activity.State{Name: activity.Starting}, nil, Watch},
		{"working", activity.State{Name: activity.Working}, nil, Watch},
		{"waiting", activity.State{Name: activity.WaitingForYou}, nil, Watch},
		{"stopping", activity.State{Name: activity.Finishing, Reason: activity.StopRequested}, nil, Watch},
		{"sealed", activity.State{Name: activity.Finishing}, sealed, Uncollected},
		{"sealed and closed", activity.State{Name: activity.Finishing, Reason: activity.CollectRequired}, sealed, Uncollected},
		{"published", activity.State{Name: activity.Ended}, published, Published},
		{"published beside damage", activity.State{Name: activity.Unknown, Reason: activity.RecordsUnreadable}, published, Published},
		{"cancelled", activity.State{Name: activity.Ended, Reason: activity.Cancelled}, &taskfacts.TaskInspection{}, Closed},
		{"interrupted", activity.State{Name: activity.Ended, Reason: activity.Interrupted}, &taskfacts.TaskInspection{}, Closed},
		{"never started", activity.State{Name: activity.Ended, Reason: activity.CancelledBeforeLaunch}, &taskfacts.TaskInspection{}, NeverStarted},
		{"queue silent", activity.State{Name: activity.Unknown, Reason: activity.QueueUnconfirmed}, nil, Watch},
		{"runner gone", activity.State{Name: activity.Unknown, Reason: activity.RunnerGone}, nil, Unproven},
		{"unreadable", activity.State{Name: activity.Unknown, Reason: activity.RecordsUnreadable}, sealed, Unproven},
		{"not submitted", activity.State{Name: activity.Unknown, Reason: activity.NotSubmitted}, nil, Unproven},
		{"settled by a person", activity.State{Name: activity.Unknown, Reason: activity.AdministrativelySettled}, nil, Unproven},
	} {
		if got := Decide(activity.Observation{State: test.state, Evidence: taskfacts.TaskEvidence{Inspection: test.inspection}}); got != test.want {
			t.Errorf("%s: %d, want %d", test.name, got, test.want)
		}
	}
}
