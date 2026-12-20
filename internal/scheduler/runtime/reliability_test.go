package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/wakefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type resultReaderFunc func(context.Context, scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error)

func (f resultReaderFunc) ReadResult(ctx context.Context, o scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
	return f(ctx, o)
}

func TestQuotaProjectionPrecedesReleaseAndRecordsOneExpirySpan(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	reliability, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("production store lacks reliability port")
	}
	policy := schedulequota.DefaultQuotaPolicy()
	policy.Enabled = true
	if err := reliability.SetQuotaPolicy(t.Context(), storefixture.ID(1), policy); err != nil {
		t.Fatal(err)
	}
	due := created.Add(time.Minute)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, due)
	until := due.Add(time.Hour)
	clock := testclock.New(due.Add(time.Second))
	reader := resultReaderFunc(func(_ context.Context, o scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
		return scheduleoccurrence.ResultFact{TaskID: o.TaskID, ObservedAt: clock.Now(), Verdict: "rejected", Code: "provider_quota_exhausted", OutcomeSHA256: strings.Repeat("a", 64), QuotaNotBefore: until}, nil
	})
	l, ctx := testLoop(t, Config{Store: store, Clock: clock, Tasks: blockedTasks(t.Context(), make(chan DispatchRequest, 4)), Evidence: reader})
	state := TaskState{Observation: scheduleoccurrence.Observation{ObservedAt: clock.Now(), Admission: task.AdmissionAdmitted, Publication: task.PublicationRejected, OutcomeSHA256: strings.Repeat("a", 64)}, Release: &scheduleoccurrence.Release{ReleasedAt: clock.Now(), Kind: scheduleoccurrence.ReleaseClosed, Ref: strings.Repeat("b", 64)}}
	if err := l.finish(ctx, taskResult{occurrence: prior, state: state}); err != nil {
		t.Fatal(err)
	}
	hold, err := reliability.QuotaHold(ctx, storefixture.ID(1))
	if err != nil || hold == nil || !hold.Until.Equal(until) {
		t.Fatalf("reservation released before quota installed: %+v %v", hold, err)
	}
	assertHeldAdmission(t, store, due, clock.Now())
	assertCompactQuotaExpiry(t, l, ctx, store, clock, due, until)
}

func TestAdmissionFailurePersistsBeforeShutdownDropsResult(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	clock := testclock.New(created.Add(30 * time.Second))
	waker := wakefixture.New()
	dispatched := make(chan string, 1)
	settle := make(chan struct{})
	diagnostic := scheduleoccurrence.AttemptFailure{Code: "supervisor_upgrade_required", Stage: "start-supervisor", NextAction: "run_supervisor_migrate", Message: "Supervisor migration required."}
	tasks := blockedTasks(t.Context(), make(chan DispatchRequest, 4))
	tasks.dispatch = func(r DispatchRequest) (TaskState, error) {
		dispatched <- r.TaskID
		select {
		case <-settle:
		case <-t.Context().Done():
			return TaskState{}, t.Context().Err()
		}
		return TaskState{Attempt: &diagnostic}, runfailure.ErrTaskCleanupUnresolved
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- Run(ctx, Config{Store: store, Clock: clock, Waker: waker, Tasks: tasks})
	}()
	t.Cleanup(func() { cancel(); testgate.Receive(t, finished) })
	wait := wakefixture.Next(t, waker)
	clock.Set(created.Add(time.Minute))
	close(wait.Wake)
	taskID := testgate.Receive(t, dispatched)
	cancel()
	close(settle)
	if err := testgate.Receive(t, done); !errors.Is(err, runfailure.ErrTaskCleanupUnresolved) {
		t.Fatalf("lost cleanup failure %v", err)
	}
	o, err := store.GetOccurrence(context.Background(), taskID)
	if err != nil || o.Attempt == nil || *o.Attempt != diagnostic || o.Release != nil {
		t.Fatalf("shutdown lost diagnostic or released unsafe task: %+v %v", o, err)
	}
}

func assertHeldAdmission(t *testing.T, store contract.Store, due, now time.Time) {
	t.Helper()
	_, err := store.ClaimAndArm(t.Context(), scheduleoccurrence.Claim{ScheduleID: storefixture.ID(1), ExpectedCursor: due, Due: due.Add(time.Minute), TaskID: storefixture.ID(91), ArmedAt: now})
	if !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("next admission bypassed hold %v", err)
	}
}

func assertCompactQuotaExpiry(t *testing.T, l *loop, ctx context.Context, store contract.Store, clock *testclock.Clock, due, until time.Time) {
	t.Helper()
	rows, err := store.ListSchedules(ctx, contract.SchedulePage{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	summary := rows.Schedules[0]
	for range 3 {
		proceed, skipErr := l.quotaSkip(ctx, &summary)
		if skipErr != nil || proceed {
			t.Fatalf("active hold not held %v %v", proceed, skipErr)
		}
	}
	h, err := store.History(ctx, contract.HistoryPage{ScheduleID: storefixture.ID(1), Limit: 10})
	if err != nil || len(h.Entries) != 1 {
		t.Fatalf("hold fragmented %+v %v", h, err)
	}
	clock.Set(until)
	proceed, err := l.quotaSkip(ctx, &summary)
	if err != nil || !proceed {
		t.Fatalf("expiry did not advance %v %v", proceed, err)
	}
	h, err = store.History(ctx, contract.HistoryPage{ScheduleID: storefixture.ID(1), Limit: 10})
	if err != nil || len(h.Entries) != 2 {
		t.Fatalf("expected one expiry span %+v %v", h, err)
	}
	span, ok := h.Entries[0].Skip()
	if !ok || span.Reason != contract.SkipQuotaExhausted || !span.From.Equal(due) || !span.To.Equal(until) {
		t.Fatalf("wrong quota interval %+v", span)
	}
}

func TestSchedulerShutdownJoinsPassiveReconciliationMailbox(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	started := make(chan struct{}, 1)
	reader := resultReaderFunc(func(ctx context.Context, _ scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
		started <- struct{}{}
		<-ctx.Done()
		return scheduleoccurrence.ResultFact{}, ctx.Err()
	})
	tasks := taskFuncs{dispatch: func(DispatchRequest) (TaskState, error) { return TaskState{}, errors.New("unexpected dispatch") }, observe: func(string) (TaskState, error) { return pending(clock.Now(), task.AdmissionUnknown), nil }}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(finished)
		done <- Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Evidence: reader})
	}()
	t.Cleanup(func() { cancel(); testgate.Receive(t, finished) })
	testgate.Receive(t, started)
	cancel()
	if err := testgate.Receive(t, done); err != nil {
		t.Fatalf("reconciliation shutdown failed: %v", err)
	}
}

type hookRunnerFunc func(context.Context, schedulehookcontract.FailureHook, schedulehookcontract.Notification) (string, error)

func (f hookRunnerFunc) RunHook(ctx context.Context, h schedulehookcontract.FailureHook, n schedulehookcontract.Notification) (string, error) {
	return f(ctx, h, n)
}

func TestPersistedProjectionStillClaimsNotificationAfterRestart(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	d := storefixture.Definition(1, created)
	d.Hook = &schedulehookcontract.FailureHook{Executable: "/installed/hook", Threshold: 1, Timeout: time.Second}
	if err := store.CreateSchedule(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	reliability, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("missing production reliability store")
	}
	if err := reliability.RecordResult(t.Context(), scheduleoccurrence.ResultFact{TaskID: prior.TaskID, ObservedAt: created.Add(61 * time.Second), Verdict: "not_created", Code: "admission_failed"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	reader := resultReaderFunc(func(context.Context, scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
		t.Error("immutable terminal evidence was unnecessarily reread")
		return scheduleoccurrence.ResultFact{}, errors.New("unexpected evidence read")
	})
	runner := hookRunnerFunc(func(_ context.Context, _ schedulehookcontract.FailureHook, n schedulehookcontract.Notification) (string, error) {
		calls++
		if n.Kind != "failure" || n.StreakCount != 1 {
			t.Errorf("wrong notice %+v", n)
		}
		return "succeeded", nil
	})
	l, ctx := testLoop(t, Config{Store: store, Clock: testclock.New(created.Add(90 * time.Second)), Evidence: reader, Hooks: runner, NewNotificationID: func() (string, error) { return storefixture.ID(100), nil }})
	for range 2 {
		if result := l.reconciler().Page(ctx, reliability, "", ""); result.Err != nil {
			t.Fatal(result.Err)
		}
	}
	if calls != 1 {
		t.Fatalf("restart lost or duplicated notification: %d", calls)
	}
}
