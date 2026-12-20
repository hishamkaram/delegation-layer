package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/claimfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSchedulerUncertainCommittedClaimOnlyObserves(t *testing.T) {
	for _, outcome := range []scheduleoccurrence.ClaimOutcome{scheduleoccurrence.ClaimUnknown, scheduleoccurrence.ClaimExisting} {
		t.Run(map[scheduleoccurrence.ClaimOutcome]string{scheduleoccurrence.ClaimUnknown: "unknown", scheduleoccurrence.ClaimExisting: "existing"}[outcome], func(t *testing.T) {
			store := storefixture.Database(t)
			created := testclock.Instant("2026-01-01T00:00:00Z")
			storefixture.Create(t, store, 1, created)
			clock := testclock.New(created.Add(30 * time.Second))
			calls := 0
			wrapped := claimfixture.Store{Store: store, Claim: func(ctx context.Context, candidate scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
				calls++
				result, err := store.ClaimAndArm(ctx, candidate)
				if err != nil {
					return result, err
				}
				if outcome == scheduleoccurrence.ClaimExisting {
					return scheduleoccurrence.ClaimResult{Outcome: outcome, TaskID: candidate.TaskID}, nil
				}
				return scheduleoccurrence.ClaimResult{}, errors.New("lost commit acknowledgement")
			}}
			started := make(chan DispatchRequest, 4)
			observed := make(chan string, 2)
			tasks := blockedTasks(t.Context(), started)
			tasks.observe = func(taskID string) (TaskState, error) {
				observed <- taskID
				return absent(clock.Now()), nil
			}
			l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock, Tasks: tasks})
			clock.Set(created.Add(time.Minute))
			scan(t, ctx, l)
			scan(t, ctx, l)
			taskID := testgate.Receive(t, observed)
			finish(t, ctx, l)
			stored, err := store.GetOccurrence(ctx, taskID)
			if err != nil || stored.Release == nil || calls != 1 || len(l.live) != 0 {
				t.Fatalf("readback=%+v error=%v claims=%d live=%d", stored, err, calls, len(l.live))
			}
			select {
			case paid := <-started:
				t.Fatalf("readback authorized paid dispatch: %+v", paid)
			default:
			}
		})
	}
}

func TestSchedulerAbsentClaimRetriesOnlyExactCandidateOnce(t *testing.T) {
	for _, commitRetry := range []bool{true, false} {
		t.Run(map[bool]string{true: "retry_commits", false: "retry_absent"}[commitRetry], func(t *testing.T) {
			testAbsentClaimRetry(t, commitRetry)
		})
	}
}

func testAbsentClaimRetry(t *testing.T, commitRetry bool) {
	t.Helper()
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	var candidates []scheduleoccurrence.Claim
	fault := errors.New("uncertain transaction")
	wrapped := claimfixture.Store{Store: store, Claim: func(ctx context.Context, claim scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
		candidates = append(candidates, claim)
		if len(candidates) == 2 && commitRetry {
			return store.ClaimAndArm(ctx, claim)
		}
		return scheduleoccurrence.ClaimResult{}, fault
	}}
	started := make(chan DispatchRequest, 4)
	l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock, Tasks: blockedTasks(t.Context(), started)})
	clock.Set(created.Add(time.Minute))
	err := l.scan(ctx)
	if len(candidates) != 2 {
		t.Fatalf("retry changed candidate count: %+v", candidates)
	}
	storefixture.AssertSameClaim(t, candidates[0], candidates[1])
	if commitRetry {
		if err != nil {
			t.Fatal(err)
		}
		testgate.Receive(t, started)
	} else {
		if !errors.Is(err, fault) {
			t.Fatalf("unresolved store fault: %v", err)
		}
		if len(l.live) != 0 {
			t.Fatal("observation-only retired attempt retained a live marker")
		}
	}
}

func TestSchedulerLiveMarkerPrecedesClaimAndExcludesReconciliation(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	started := make(chan DispatchRequest, 4)
	observed := make(chan string, 4)
	tasks := blockedTasks(t.Context(), started)
	tasks.observe = func(taskID string) (TaskState, error) {
		observed <- taskID
		return absent(clock.Now()), nil
	}
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: tasks})
	l.config.Store = claimfixture.Store{Store: store, Claim: func(ctx context.Context, claim scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
		if !l.live[claim.TaskID] {
			return scheduleoccurrence.ClaimResult{}, task.ErrInvariantFault
		}
		return store.ClaimAndArm(ctx, claim)
	}}
	clock.Set(created.Add(time.Minute))
	scan(t, ctx, l)
	testgate.Receive(t, started)
	for range 3 {
		l.observationRound++
		scan(t, ctx, l)
	}
	select {
	case taskID := <-observed:
		t.Fatalf("observed live dispatch %s", taskID)
	default:
	}
}

func TestSchedulerPauseRaceConflictsAreNotFatalOrDuplicate(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	wrapped := claimfixture.Store{Store: store, Claim: func(ctx context.Context, claim scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
		err := store.ChangeState(ctx, contract.StateChange{ScheduleID: claim.ScheduleID, From: contract.StateEnabled, To: contract.StatePaused})
		if err != nil {
			return scheduleoccurrence.ClaimResult{}, err
		}
		return store.ClaimAndArm(ctx, claim)
	}}
	started := make(chan DispatchRequest, 4)
	l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock, Tasks: blockedTasks(t.Context(), started)})
	clock.Set(created.Add(time.Minute))
	scan(t, ctx, l)
	scan(t, ctx, l)
	if len(storefixture.History(t, store, storefixture.ID(1))) != 0 {
		t.Fatal("pause race armed or skipped a tick")
	}
	select {
	case request := <-started:
		t.Fatalf("paused schedule dispatched: %+v", request)
	default:
	}
}

func TestSchedulerCommittedClaimDispatchesDespiteStopAfterCommit(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(time.Minute))
	started := make(chan DispatchRequest, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wrapped := claimfixture.Store{Store: store, Claim: func(claimCtx context.Context, candidate scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
		result, err := store.ClaimAndArm(claimCtx, candidate)
		if err == nil {
			cancel() // Deterministically stop after commit, before its caller resumes.
		}
		return result, err
	}}
	tasks := blockedTasks(t.Context(), started)
	tasks.dispatch = func(request DispatchRequest) (TaskState, error) {
		started <- request
		return absent(clock.Now()), nil
	}
	l, _ := testLoop(t, Config{Store: wrapped, Clock: clock, Tasks: tasks})
	page, err := store.ListSchedules(ctx, contract.SchedulePage{Limit: 1})
	if err != nil || len(page.Schedules) != 1 {
		t.Fatalf("schedule fixture: %+v %v", page, err)
	}
	if err = l.admit(ctx, page.Schedules[0], clock.Now()); err != nil {
		t.Fatal(err)
	}
	if l.admissions != 1 {
		t.Fatal("stop discarded an already committed admission")
	}
	request := testgate.Receive(t, started)
	l.workers.Wait()
	stored, err := store.GetOccurrence(t.Context(), request.TaskID)
	if err != nil || stored.TaskID != request.TaskID || stored.Release != nil {
		t.Fatalf("committed occurrence changed: %+v %v", stored, err)
	}
	select {
	case extra := <-started:
		t.Fatalf("duplicate dispatch: %+v", extra)
	default:
	}
}
