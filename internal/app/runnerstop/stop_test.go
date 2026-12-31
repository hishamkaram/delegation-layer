package runnerstop

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"

	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type runnerBudgetLifetime struct {
	terminateCalls atomic.Int32
}

func (*runnerBudgetLifetime) StartCommand(*exec.Cmd, func() error) error { return nil }

func (*runnerBudgetLifetime) FinishCommand(context.Context, *exec.Cmd) error { return nil }

func (l *runnerBudgetLifetime) Terminate(context.Context) error {
	l.terminateCalls.Add(1)
	return nil
}

func (*runnerBudgetLifetime) CloseTask(context.Context) error { return nil }

func TestBudgetPreparePersistsBeforeCanceledCallbackAndReleasesPermit(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)

	var supervisorEvents atomic.Int32
	stopper := newAppBudgetStopper(t, td, meta, &supervisorEvents)
	deadline := time.Now().Add(time.Minute)
	request := prepareBudgetRequest(t, stopper, deadline)
	saved := readPreparedBudgetRequest(t, td, deadline)

	ctx := canceledBudgetContext()
	assertCanceledBudgetCallback(t, request, ctx)
	assertNoSupervisorEvents(t, &supervisorEvents)
	assertBudgetRequestPreserved(t, td, saved)
	assertBudgetCallbackReleased(t, request, ctx)
	assertNoSupervisorEvents(t, &supervisorEvents)
}

func TestBudgetLifetimeAcknowledgesWithoutClaimingTerminationObservation(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)

	var supervisorEvents atomic.Int32
	lifetimeOwner := &runnerBudgetLifetime{}
	stopper := newAppBudgetStopper(t, td, meta, &supervisorEvents)
	stopper.lifetime = lifetimeOwner
	request := prepareBudgetRequest(t, stopper, time.Now().Add(time.Minute))
	if err := request(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls := lifetimeOwner.terminateCalls.Load(); calls != 1 {
		t.Fatalf("lifetime termination calls = %d, want 1", calls)
	}
	records, err := td.ReadStopRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Reply == nil || !records[0].Reply.Acknowledged {
		t.Fatalf("budget stop reply = %+v, want one acknowledged reply", records)
	}
	if records[0].Observation != nil {
		t.Fatalf("worker published guardian-owned termination observation: %+v", records[0].Observation)
	}
	assertNoSupervisorEvents(t, &supervisorEvents)
}

type recordingLifetime struct {
	runnerBudgetLifetime
	causes []string
}

func (l *recordingLifetime) TerminateForCause(_ context.Context, cause string) error {
	l.causes = append(l.causes, cause)
	return nil
}

// Ending a blocked provider is not an expired limit, so it must leave no stop
// record that a reader would show as a timeout.
func TestRecoveryStopNamesItsCauseAndSavesNoRequest(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	var supervisorEvents atomic.Int32
	stopper := newAppBudgetStopper(t, td, meta, &supervisorEvents)

	stopper.lifetime = &runnerBudgetLifetime{}
	if _, err := stopper.PrepareStop(time.Now(), "recovery"); !errors.Is(err, errCauseUnsupported) {
		t.Fatalf("lifetime without causes: %v", err)
	}
	lifetime := &recordingLifetime{}
	stopper.lifetime = lifetime
	request, err := stopper.PrepareStop(time.Now(), "recovery")
	if err != nil {
		t.Fatal(err)
	}
	if err = request(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lifetime.causes, []string{"recovery"}) || lifetime.terminateCalls.Load() != 0 {
		t.Fatalf("causes=%v plain terminations=%d", lifetime.causes, lifetime.terminateCalls.Load())
	}
	if records, err := td.ReadStopRecords(); err != nil || len(records) != 0 {
		t.Fatalf("stop records=%+v %v", records, err)
	}
	assertNoSupervisorEvents(t, &supervisorEvents)
}

func newAppBudgetStopper(t *testing.T, td *taskdir.TaskDir, meta *metarecord.MetaRecord, supervisorEvents *atomic.Int32) *Stopper {
	t.Helper()
	client, err := pueue.NewClient(meta.SupervisorConfig, pueue.Options{Observer: func(queueprotocol.CommandEvent) {
		supervisorEvents.Add(1)
	}})
	if err != nil {
		t.Fatal(err)
	}
	return &Stopper{client: client, taskDir: td}
}

func prepareBudgetRequest(t *testing.T, stopper *Stopper, deadline time.Time) execexpiry.BudgetRequest {
	t.Helper()
	request, err := stopper.PrepareBudget(deadline)
	if err != nil {
		t.Fatal(err)
	}
	if request == nil {
		t.Fatal("budget preparation returned no callback")
	}
	return request
}

func readPreparedBudgetRequest(t *testing.T, td *taskdir.TaskDir, deadline time.Time) *stoprecord.StopRequestRecord {
	t.Helper()
	saved, err := td.ReadStopRequest("budget")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Deadline != deadline.UTC().Format(time.RFC3339Nano) || saved.NumericTaskID == nil || *saved.NumericTaskID != 7 {
		t.Fatalf("budget request was not durably bound before callback: %+v", saved)
	}
	return saved
}

func canceledBudgetContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func assertCanceledBudgetCallback(t *testing.T, request execexpiry.BudgetRequest, ctx context.Context) {
	t.Helper()
	if err := request(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled budget callback error=%v", err)
	}
}

func assertNoSupervisorEvents(t *testing.T, supervisorEvents *atomic.Int32) {
	t.Helper()
	if count := supervisorEvents.Load(); count != 0 {
		t.Fatalf("canceled callback invoked supervisor %d times", count)
	}
}

func assertBudgetRequestPreserved(t *testing.T, td *taskdir.TaskDir, saved *stoprecord.StopRequestRecord) {
	t.Helper()
	savedAfter, err := td.ReadStopRequest("budget")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(savedAfter, saved) {
		t.Fatalf("canceled callback changed durable request: before=%+v after=%+v", saved, savedAfter)
	}
}

func assertBudgetCallbackReleased(t *testing.T, request execexpiry.BudgetRequest, ctx context.Context) {
	t.Helper()
	if err := request(ctx); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("released budget permit remained usable: %v", err)
	}
}
