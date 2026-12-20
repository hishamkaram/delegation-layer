package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/wakefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestSchedulerRunShutdownJoinsHeldPendingControl(t *testing.T) {
	store, taskStore, lease := storefixture.DatabaseWithOwner(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	waker := wakefixture.New()
	started := make(chan DispatchRequest, 4)
	settle := make(chan struct{})
	ownerCtx := t.Context()
	var settled atomic.Bool
	tasks := blockedTasks(t.Context(), started)
	tasks.dispatch = func(request DispatchRequest) (TaskState, error) {
		started <- request
		select {
		case <-settle: // Owned control completion is unrelated to service stop.
		case <-ownerCtx.Done():
			return TaskState{}, ownerCtx.Err()
		}
		settled.Store(true)
		return absent(clock.Now()), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	type runResult struct {
		err     error
		settled bool
	}
	done := make(chan runResult, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		err := Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Waker: waker})
		done <- runResult{err: errors.Join(err, lease.Close()), settled: settled.Load()}
	}()
	t.Cleanup(func() {
		cancel()
		testgate.Receive(t, finished)
	})
	wait := wakefixture.Next(t, waker)
	clock.Set(created.Add(time.Minute))
	close(wait.Wake)
	request := testgate.Receive(t, started)
	wait = wakefixture.Next(t, waker)
	cancel()
	testgate.Receive(t, wait.Context.Done())
	storefixture.AssertOwnerHeld(t, taskStore)
	close(settle)
	result := testgate.Receive(t, done)
	if result.err != nil || !result.settled {
		t.Fatalf("Run returned before control settlement: %+v", result)
	}
	// The test owns Store. Shutdown must preserve the armed row for recovery.
	stored, err := store.GetOccurrence(context.Background(), request.TaskID)
	if err != nil || stored.Release != nil {
		t.Fatalf("shutdown occurrence=%+v %v", stored, err)
	}
	if acquired, acquireErr := scheduler.AcquireOwnerLease(ownerCtx, taskStore); acquireErr != nil {
		t.Fatalf("caller could not reacquire after settled Run: %v", acquireErr)
	} else if closeErr := acquired.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestSchedulerRunJoinsObservationOnCancellation(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	waker := wakefixture.New()
	observed := make(chan string, 1)
	settle := make(chan struct{})
	ownerCtx := t.Context()
	tasks := blockedTasks(t.Context(), make(chan DispatchRequest, 4))
	var settled atomic.Bool
	tasks.observe = func(taskID string) (TaskState, error) {
		observed <- taskID
		select {
		case <-settle:
		case <-ownerCtx.Done():
			return TaskState{}, ownerCtx.Err()
		}
		settled.Store(true)
		return pending(clock.Now(), task.AdmissionUnknown), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	type runResult struct {
		err     error
		settled bool
	}
	done := make(chan runResult, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		err := Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Waker: waker})
		done <- runResult{err: err, settled: settled.Load()}
	}()
	t.Cleanup(func() { cancel(); testgate.Receive(t, finished) })
	if got := testgate.Receive(t, observed); got != prior.TaskID {
		t.Fatalf("observed %s", got)
	}
	wait := wakefixture.Next(t, waker)
	cancel()
	testgate.Receive(t, wait.Context.Done())
	close(settle)
	result := testgate.Receive(t, done)
	if result.err != nil || !result.settled {
		t.Fatalf("unjoined observation: %+v", result)
	}
}

func TestSchedulerNativeClockCancellationAndRequiredOwners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (timerWaker{}).Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("native wait: %v", err)
	}
	if err := Run(ctx, Config{}); err == nil {
		t.Fatal("missing owners accepted")
	}
	store := storefixture.Database(t)
	if err := Run(ctx, Config{Store: store, Tasks: blockedTasks(t.Context(), make(chan DispatchRequest, 4))}); err != nil {
		t.Fatalf("canceled Run: %v", err)
	}
	if _, err := store.ListSchedules(context.Background(), contract.SchedulePage{Limit: 100}); err != nil {
		t.Fatalf("Run closed caller-owned Store: %v", err)
	}
}

func TestSchedulerRunPreservesRootIdentityFaultOnShutdown(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	waker := wakefixture.New()
	started := make(chan DispatchRequest, 1)
	settle := make(chan struct{})
	ownerCtx := t.Context()
	tasks := blockedTasks(t.Context(), started)
	tasks.dispatch = func(request DispatchRequest) (TaskState, error) {
		started <- request
		select {
		case <-settle:
		case <-ownerCtx.Done():
			return TaskState{}, ownerCtx.Err()
		}
		return TaskState{}, errors.Join(runfailure.ErrRootIdentity, taskfault.ErrIdentityMismatch)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Waker: waker})
	}()
	t.Cleanup(func() { cancel(); testgate.Receive(t, finished) })
	wait := wakefixture.Next(t, waker)
	clock.Set(created.Add(time.Minute))
	close(wait.Wake)
	testgate.Receive(t, started)
	wait = wakefixture.Next(t, waker)
	cancel()
	testgate.Receive(t, wait.Context.Done())
	close(settle)
	if err := testgate.Receive(t, done); !errors.Is(err, runfailure.ErrRootIdentity) || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("shutdown hid root identity fault: %v", err)
	}
}
