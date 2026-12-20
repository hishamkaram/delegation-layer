package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSchedulerFreshDueObservationOverridesEarlierIdleVisit(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 91, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(2*time.Minute - 500*time.Millisecond))
	observed := make(chan string, 2)
	started := make(chan DispatchRequest, 1)
	calls := 0
	tasks := blockedTasks(t.Context(), started)
	tasks.observe = func(taskID string) (TaskState, error) {
		observed <- taskID
		calls++
		if calls == 1 {
			return pending(clock.Now(), task.AdmissionAdmitted), nil
		}
		return absent(clock.Now()), nil
	}
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks})
	scan(t, ctx, l)
	testgate.Receive(t, observed)
	finish(t, ctx, l)
	clock.Set(created.Add(2*time.Minute + 100*time.Millisecond))
	scan(t, ctx, l)
	if l.reconciling != prior.TaskID {
		t.Fatal("fresh due tick reused the earlier idle observation")
	}
	if got := testgate.Receive(t, observed); got != prior.TaskID {
		t.Fatalf("observed %s instead of blocked occurrence %s", got, prior.TaskID)
	}
	finish(t, ctx, l)
	scan(t, ctx, l)
	request := testgate.Receive(t, started)
	if request.TaskID == prior.TaskID {
		t.Fatal("new occurrence reused the prior task identity")
	}
	stored, err := store.GetOccurrence(ctx, prior.TaskID)
	if err != nil || stored.Release == nil {
		t.Fatalf("due observation did not release prior reservation: %+v %v", stored, err)
	}
}

func TestSchedulerObservationCadenceDoesNotRequireAnUninterruptedIdleWait(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 91, created, created.Add(time.Minute))
	if err := store.ChangeState(context.Background(), contract.StateChange{
		ScheduleID: storefixture.ID(1), From: contract.StateEnabled, To: contract.StatePaused,
	}); err != nil {
		t.Fatal(err)
	}
	start := created.Add(90 * time.Second)
	clock := testclock.New(start)
	observed := make(chan string, 2)
	tasks := blockedTasks(t.Context(), make(chan DispatchRequest, 1))
	tasks.observe = func(taskID string) (TaskState, error) {
		observed <- taskID
		return pending(clock.Now(), task.AdmissionAdmitted), nil
	}
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks})
	scan(t, ctx, l)
	testgate.Receive(t, observed)
	finish(t, ctx, l)
	// Result-driven scans can repeatedly interrupt the idle timer. They must
	// neither spin observations at unchanged time nor prevent later revisits.
	for step := 1; step <= 4; step++ {
		clock.Set(start.Add(time.Duration(step) * 200 * time.Millisecond))
		scan(t, ctx, l)
		if l.reconciling != "" {
			t.Fatal("idle occurrence was observed again before its cadence elapsed")
		}
	}
	clock.Set(start.Add(time.Second))
	scan(t, ctx, l)
	if l.reconciling != prior.TaskID {
		t.Fatal("observation cadence depended on completing an idle wait")
	}
	testgate.Receive(t, observed)
	finish(t, ctx, l)
}

func TestSchedulerDueObservationPriorityAndFairIdleRevisit(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	for number := 1; number <= 3; number++ {
		storefixture.Create(t, store, number, created)
		storefixture.ClaimPrior(t, store, number, 90+number, created, created.Add(time.Minute))
	}
	if err := store.ChangeState(context.Background(), contract.StateChange{ScheduleID: storefixture.ID(1), From: contract.StateEnabled, To: contract.StateDeleted}); err != nil {
		t.Fatal(err)
	}
	if err := store.ChangeState(context.Background(), contract.StateChange{ScheduleID: storefixture.ID(3), From: contract.StateEnabled, To: contract.StatePaused}); err != nil {
		t.Fatal(err)
	}
	clock := testclock.New(created.Add(90 * time.Second))
	observed := make(chan string, 4)
	gate := make(chan struct{}, 4)
	ownerCtx := t.Context()
	tasks := blockedTasks(t.Context(), make(chan DispatchRequest, 4))
	tasks.observe = func(taskID string) (TaskState, error) {
		observed <- taskID
		select {
		case <-gate:
			return pending(clock.Now(), task.AdmissionAdmitted), nil
		case <-ownerCtx.Done():
			return TaskState{}, ownerCtx.Err()
		}
	}
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks})
	clock.Set(created.Add(2 * time.Minute))
	scan(t, ctx, l)
	if got := testgate.Receive(t, observed); got != storefixture.ID(92) {
		t.Fatalf("idle observation beat due reservation: %s", got)
	}
	for range 2 {
		scan(t, ctx, l)
	}
	select {
	case duplicate := <-observed:
		t.Fatalf("concurrent reconciliation %s", duplicate)
	default:
	}
	gate <- struct{}{}
	finish(t, ctx, l)
	// Due occurrence is already visited this round. Idle rotation continues
	// through deleted and paused definitions, without waiting for task closure.
	for _, want := range []string{storefixture.ID(93), storefixture.ID(91)} {
		scan(t, ctx, l)
		if got := testgate.Receive(t, observed); got != want {
			t.Fatalf("idle rotation=%s want %s", got, want)
		}
		gate <- struct{}{}
		finish(t, ctx, l)
	}
	l.observationRound++
	scan(t, ctx, l)
	if got := testgate.Receive(t, observed); got != storefixture.ID(92) {
		t.Fatalf("unresolved occurrence not revisited: %s", got)
	}
}

func TestSchedulerHeldTickRetainsLastValidatedAdmissionAcrossRollback(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	gate := make(chan struct{})
	ownerCtx := t.Context()
	tasks := blockedTasks(t.Context(), make(chan DispatchRequest, 4))
	tasks.observe = func(string) (TaskState, error) {
		select {
		case <-gate:
			return pending(clock.Now(), task.AdmissionAdmitted), nil
		case <-ownerCtx.Done():
			return TaskState{}, ownerCtx.Err()
		}
	}
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks})
	clock.Set(created.Add(2 * time.Minute))
	scan(t, ctx, l)
	close(gate)
	finish(t, ctx, l)
	stored, err := store.GetOccurrence(ctx, prior.TaskID)
	if err != nil || stored.Observation == nil || stored.Observation.Admission != task.AdmissionAdmitted {
		t.Fatalf("validated observation: %+v %v", stored, err)
	}
	clock.Set(created.Add(90 * time.Second))
	scan(t, ctx, l)
	clock.Set(created.Add(2*time.Minute + 5*time.Second))
	scan(t, ctx, l)
	span, ok := storefixture.History(t, store, storefixture.ID(1))[0].Skip()
	if !ok || span.Reason != contract.SkipOverlapActive {
		t.Fatalf("rollback lost fresh candidate/admission: %+v", span)
	}
}
