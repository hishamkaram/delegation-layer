package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/joinfixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/reconciliation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestReleaseProjectionTaskFaultDoesNotStopOtherSchedules(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	storefixture.Create(t, store, 2, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	observed := make(chan string, 1)
	started := make(chan DispatchRequest, 1)
	tasks := taskFuncs{observe: func(taskID string) (TaskState, error) { observed <- taskID; return absent(clock.Now()), nil }, dispatch: func(request DispatchRequest) (TaskState, error) { started <- request; return absent(clock.Now()), nil }}
	reader := resultReaderFunc(func(_ context.Context, o scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
		if o.ScheduleID == storefixture.ID(1) {
			return scheduleoccurrence.ResultFact{}, task.ErrEvidenceFault
		}
		return scheduleoccurrence.ResultFact{TaskID: o.TaskID, ObservedAt: clock.Now(), Verdict: "not_created", Code: "admission_failed"}, nil
	})
	var events []Event
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks, Evidence: reader, Report: func(event Event) { events = append(events, event) }})
	scan(t, ctx, l)
	testgate.Receive(t, observed)
	finish(t, ctx, l)
	assertReservationHeld(t, ctx, store, prior.TaskID)
	clock.Set(created.Add(2 * time.Minute))
	scan(t, ctx, l)
	request := testgate.Receive(t, started)
	if request.Definition.ScheduleID != storefixture.ID(2) {
		t.Fatalf("affected schedule retried instead of admitting healthy schedule: %+v", request)
	}
	for l.admissions > 0 {
		finish(t, ctx, l)
	}
	assertReservationHeld(t, ctx, store, prior.TaskID)
	healthy, err := store.GetOccurrence(ctx, request.TaskID)
	if err != nil || healthy.Release == nil {
		t.Fatalf("healthy schedule did not finish: %+v %v", healthy, err)
	}
	for _, event := range events {
		if event.TaskID == prior.TaskID && event.Code == "evidence_unavailable" {
			return
		}
	}
	t.Fatal("isolated evidence fault was not reported")
}

func assertReservationHeld(t *testing.T, ctx context.Context, store contract.Store, taskID string) {
	t.Helper()
	stored, err := store.GetOccurrence(ctx, taskID)
	if err != nil || stored.Release != nil {
		t.Fatalf("unreadable evidence released reservation: %+v %v", stored, err)
	}
}

func TestResultReaderCleanupFaultIsFatalInBothPaths(t *testing.T) {
	for _, background := range []bool{false, true} {
		t.Run(map[bool]string{false: "before_release", true: "background"}[background], func(t *testing.T) {
			store := storefixture.Database(t)
			created := testclock.Instant("2026-01-01T00:00:00Z")
			storefixture.Create(t, store, 1, created)
			prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
			clock := testclock.New(created.Add(90 * time.Second))
			retained := errors.New("reader cleanup still owns resources")
			reader := resultReaderFunc(func(context.Context, scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
				return scheduleoccurrence.ResultFact{}, errors.Join(runfailure.ErrTaskCleanupUnresolved, retained)
			})
			l, ctx := testLoop(t, Config{Store: store, Clock: clock, Evidence: reader})
			var resultErr error
			if background {
				reliability, ok := store.(contract.ReliabilityStore)
				if !ok {
					t.Fatal("missing reliability store")
				}
				resultErr = l.reconciler().Page(ctx, reliability, "", "").Err
			} else {
				resultErr = l.finish(ctx, taskResult{occurrence: prior, state: absent(clock.Now())})
			}
			if !errors.Is(resultErr, runfailure.ErrTaskCleanupUnresolved) || !errors.Is(resultErr, retained) {
				t.Fatalf("cleanup owner fault was hidden: %v", resultErr)
			}
			assertReservationHeld(t, ctx, store, prior.TaskID)
		})
	}
}

func TestSelectedReliabilityResultRetiresBeforeWakerJoinFault(t *testing.T) {
	clock := testclock.New(testclock.Instant("2026-01-01T00:00:00Z"))
	waker, release := joinfixture.Fault(t)
	l, parent := testLoop(t, Config{Clock: clock, Waker: waker})
	l.reliabilityResults = make(chan reconciliation.Result, 1)
	l.reliabilityRunning = true
	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { cancel(); release(); testgate.Receive(t, joined) })
	go func() { defer close(joined); done <- l.wait(ctx) }()
	waker.AwaitEntry(t)
	resultFault := errors.New("reconciliation storage failure")
	l.reliabilityResults <- reconciliation.Result{Err: resultFault}
	// The waker cannot return until wait selects the result and cancels its wait.
	waker.AwaitReturn(t)
	release()
	if err := testgate.Receive(t, done); !errors.Is(err, waker.Fault) || !errors.Is(err, resultFault) {
		t.Fatalf("lost waker or result fault: %v", err)
	}
	if l.reliabilityRunning {
		t.Fatal("consumed result still marked running; Run shutdown would wait forever")
	}
}
