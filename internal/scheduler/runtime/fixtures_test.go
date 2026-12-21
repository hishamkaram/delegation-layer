package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type taskFuncs struct {
	dispatch func(DispatchRequest) (TaskState, error)
	observe  func(string) (TaskState, error)
}

func (f taskFuncs) Dispatch(request DispatchRequest) (TaskState, error) {
	return f.dispatch(request)
}

func (f taskFuncs) Observe(id string) (TaskState, error) {
	return f.observe(id)
}

func testLoop(t *testing.T, config Config) (*loop, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	counter := 1000
	config.NewTaskID = func() (string, error) { counter++; return storefixture.ID(counter), nil }
	l := &loop{
		config: config, startup: config.Clock.Now(), live: make(map[string]bool), held: make(map[string]time.Time),
		observedRound: make(map[string]uint64), observedDue: make(map[string]time.Time), results: make(chan taskResult, AdmissionLimit+1),
	}
	t.Cleanup(func() { cancel(); l.workers.Wait() })
	return l, ctx
}

func scan(t *testing.T, ctx context.Context, l *loop) {
	t.Helper()
	if err := l.scan(ctx); err != nil {
		t.Fatal(err)
	}
}

func finish(t *testing.T, ctx context.Context, l *loop) {
	t.Helper()
	if err := l.finish(ctx, testgate.Receive(t, l.results)); err != nil {
		t.Fatal(err)
	}
}

func pending(now time.Time, admission task.Admission) TaskState {
	return TaskState{Observation: scheduleoccurrence.Observation{
		ObservedAt: now, Admission: admission,
		Liveness: task.LivenessUndetermined, Publication: task.PublicationPending,
	}}
}

func absent(now time.Time) TaskState {
	state := pending(now, task.AdmissionNotAdmitted)
	state.Release = &scheduleoccurrence.Release{ReleasedAt: now, Kind: scheduleoccurrence.ReleaseNotCreated, Ref: "task_absent"}
	return state
}

// The test owns this context. It settles unfinished fixture operations before
// cleanup joins the loop; stopping the service never cancels this owner.
func blockedTasks(ownerCtx context.Context, started chan<- DispatchRequest) taskFuncs {
	return taskFuncs{dispatch: func(request DispatchRequest) (TaskState, error) {
		started <- request
		<-ownerCtx.Done()
		return TaskState{}, ownerCtx.Err()
	}, observe: func(string) (TaskState, error) {
		<-ownerCtx.Done()
		return TaskState{}, ownerCtx.Err()
	}}
}
