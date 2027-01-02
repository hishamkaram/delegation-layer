package scheduleattempt

import (
	"errors"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
)

// A temporary refusal advises the next occurrence only when the observation
// proves that the refused one created no task.
func TestObserveAdvisesWithTheProvenTaskRecord(t *testing.T) {
	released := func(kind scheduleoccurrence.ReleaseKind) schedulerruntime.TaskState {
		return schedulerruntime.TaskState{Release: &scheduleoccurrence.Release{Kind: kind}}
	}
	unreadable := errors.New("task store unreadable")
	for name, tc := range map[string]struct {
		record     string
		observed   schedulerruntime.TaskState
		observeErr error
		want       string
	}{
		"proven absent":       {"unknown", released(scheduleoccurrence.ReleaseNotCreated), nil, "wait_next_occurrence"},
		"task exists":         {"unknown", released(scheduleoccurrence.ReleaseClosed), nil, "stop_and_report"},
		"nothing released":    {"unknown", schedulerruntime.TaskState{}, nil, "stop_and_report"},
		"failed observation":  {"unknown", schedulerruntime.TaskState{}, unreadable, "stop_and_report"},
		"created by dispatch": {"created", released(scheduleoccurrence.ReleaseClosed), nil, "inspect_schedule_execution"},
	} {
		for cause, err := range map[string]error{
			"supervisor is starting": admissionfailure.WithStage("start-supervisor", startcontention.InProgress(task.ErrLockBusy)),
			"resource pressure":      &taskresourcepressure.ResourcePressureError{},
		} {
			t.Run(name+"/"+cause, func(t *testing.T) {
				state, observeErr := Observe("task", tc.record, err, func(string) (schedulerruntime.TaskState, error) { return tc.observed, tc.observeErr })
				if state.Attempt == nil || state.Attempt.NextAction != tc.want {
					t.Fatalf("saved failure = %+v, want %s", state.Attempt, tc.want)
				}
				if !errors.Is(observeErr, err) || (tc.observeErr != nil && !errors.Is(observeErr, tc.observeErr)) {
					t.Fatalf("cause lost: %v", observeErr)
				}
			})
		}
	}
	state, err := Observe("task", "created", nil, func(string) (schedulerruntime.TaskState, error) {
		return released(scheduleoccurrence.ReleaseClosed), nil
	})
	if err != nil || state.Attempt != nil {
		t.Fatalf("admitted occurrence saved a failure: %+v, %v", state.Attempt, err)
	}
}
