package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/wakefixture"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSchedulerCleanupUnresolvedJoinsAllWorkersAndErrorGraphs(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "fault-first", true: "cancel-first"}[cancelFirst], func(t *testing.T) { exerciseSchedulerCleanupUnresolved(t, cancelFirst) })
	}
}

func exerciseSchedulerCleanupUnresolved(t *testing.T, cancelFirst bool) {
	t.Helper()
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	storefixture.Create(t, store, 2, created)
	clock := testclock.New(created.Add(30 * time.Second))
	waker := wakefixture.New()
	started := make(chan DispatchRequest, 2)
	reported := make(chan Event, 2)
	firstRelease, secondRelease := make(chan struct{}), make(chan struct{})
	var firstOnce, secondOnce sync.Once
	releaseFirst := func() { firstOnce.Do(func() { close(firstRelease) }) }
	releaseSecond := func() { secondOnce.Do(func() { close(secondRelease) }) }
	first, second := errors.New("first retained owner"), errors.New("second retained owner")
	tasks := taskFuncs{observe: func(string) (TaskState, error) { return pending(clock.Now(), task.AdmissionUnknown), nil }, dispatch: func(request DispatchRequest) (TaskState, error) {
		started <- request
		if request.Definition.ScheduleID == storefixture.ID(1) {
			<-firstRelease
			return TaskState{}, fmt.Errorf("first: %w", errors.Join(runfailure.ErrTaskCleanupUnresolved, first, task.ErrInvariantFault))
		}
		<-secondRelease
		return TaskState{}, fmt.Errorf("second: %w", errors.Join(runfailure.ErrTaskCleanupUnresolved, second))
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	finished := make(chan struct{})
	t.Cleanup(func() { cancel(); releaseFirst(); releaseSecond(); testgate.Receive(t, finished) })
	go func() {
		defer close(finished)
		done <- Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Waker: waker, Report: func(event Event) {
			if event.Code == "task_error" {
				reported <- event
			}
		}})
	}()
	wait := wakefixture.Next(t, waker)
	clock.Set(created.Add(time.Minute))
	close(wait.Wake)
	testgate.Receive(t, started)
	testgate.Receive(t, started)
	if cancelFirst {
		wait = wakefixture.Next(t, waker)
		cancel()
		testgate.Receive(t, wait.Context.Done())
	}
	releaseFirst()
	if !cancelFirst {
		testgate.Receive(t, reported)
	}
	select {
	case err := <-done:
		t.Fatalf("Run discarded the second invocation: %v", err)
	default:
	}
	releaseSecond()
	if !cancelFirst {
		testgate.Receive(t, reported)
		cancel()
	}
	err := testgate.Receive(t, done)
	for _, cause := range []error{runfailure.ErrTaskCleanupUnresolved, first, second, task.ErrInvariantFault} {
		if !errors.Is(err, cause) {
			t.Fatalf("Run lost marked graph cause %v: %v", cause, err)
		}
	}
	for _, number := range []int{1, 2} {
		for _, entry := range storefixture.History(t, store, storefixture.ID(number)) {
			if occurrence, ok := entry.Occurrence(); ok && occurrence.Release != nil {
				t.Fatal("cleanup fault fabricated task release")
			}
		}
	}
}

func TestSchedulerTaskCleanupMarkerPrecedesCancellationAndState(t *testing.T) {
	first := errors.New("retained descriptor")
	l, ctx := testLoop(t, Config{Clock: testclock.New(testclock.Instant("2026-01-01T00:00:00Z"))})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	occurrence := scheduleoccurrence.Occurrence{TaskID: storefixture.ID(3), ScheduleID: storefixture.ID(1)}
	l.admissions = 1
	l.live[occurrence.TaskID] = true
	err := l.finish(canceled, taskResult{occurrence: occurrence, err: errors.Join(runfailure.ErrTaskCleanupUnresolved, first), dispatch: true})
	if !errors.Is(err, first) || !errors.Is(err, runfailure.ErrTaskCleanupUnresolved) {
		t.Fatalf("marker replaced by cancellation/state: %v", err)
	}
}
