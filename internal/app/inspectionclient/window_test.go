package inspectionclient_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionclient"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuewindow"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestReconcileInspectionWorkerUsesInspectionObservationWindow(t *testing.T) {
	fixture := newInspectionWorkerTimeoutFixture(t)
	deadline := fixture.operation.Deadline()
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	call := fixture.start(t, ctx)
	queuewindow.Wait(t, ctx, fixture.entered, "status completion gate")

	// This is a negative wait at the supplied observation boundary. The
	// operation keeps its original admission deadline throughout the call.
	faultContext, cancelFault := context.WithTimeout(ctx, 2*queuewindow.ObservationTimeout)
	defer cancelFault()
	select {
	case <-call.done:
		t.Errorf("worker abandoned valid status within its inspection window: %v", call.err)
	case <-faultContext.Done():
	}
	fixture.release()
	queuewindow.Wait(t, ctx, call.done, "worker reconciliation")
	if call.err != nil || call.client == nil {
		t.Fatalf("delayed valid status prevented worker startup: client=%v err=%v", call.client, call.err)
	}
	if got, ok := ctx.Deadline(); !ok || !got.Equal(deadline) || !fixture.operation.Deadline().Equal(deadline) || ctx.Err() != nil {
		t.Fatalf("reconciliation changed or exhausted the admission deadline: deadline=%v context=%v err=%v", deadline, got, ctx.Err())
	}
	if call.identity.NumericTaskID == nil || *call.identity.NumericTaskID != 7 {
		t.Fatalf("worker did not retain the exact running job: %+v", call.identity)
	}
	receipt, receiptErr := fixture.operation.ReceiptContext(ctx)
	if receiptErr != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("worker startup did not record its exact receipt: receipt=%+v err=%v", receipt, receiptErr)
	}
}

func TestReconcileInspectionWorkerRetainsPendingAtContextDeadline(t *testing.T) {
	fixture := newInspectionWorkerTimeoutFixture(t)
	deadline := fixture.operation.Deadline()
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	defer cancel()
	call := fixture.start(t, ctx)
	readyContext, cancelReady := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelReady()
	queuewindow.Wait(t, readyContext, fixture.entered, "status completion gate")
	ctx.Expire()
	joinContext, cancelJoin := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelJoin()
	queuewindow.Wait(t, joinContext, call.done, "expired worker reconciliation")

	var inFlight *pueue.InFlightError
	if !errors.Is(call.err, queueprotocol.ErrInFlight) || !errors.As(call.err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("worker discarded the unfinished status owner at its deadline: %v", call.err)
	}
	if call.client != nil || call.identity.NumericTaskID != nil || !fixture.operation.Deadline().Equal(deadline) || fixture.operation.Expired(time.Now()) {
		t.Fatalf("caller expiry changed the worker operation: client=%v identity=%+v deadline=%v", call.client, call.identity, fixture.operation.Deadline())
	}
	if _, done := inFlight.Pending.Result(); done {
		t.Fatal("pending status completed before the fixture gate was released")
	}
	if receipt, receiptErr := fixture.operation.ReceiptContext(joinContext); receiptErr != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("unfinished status changed the staged startup receipt: receipt=%+v err=%v", receipt, receiptErr)
	}
	fixture.release()
	queuewindow.Wait(t, joinContext, inFlight.Pending.Done(), "owned status completion")
	queuewindow.AssertResult(t, inFlight.Pending)
}

func TestReconcileInspectionWorkerPreservesReturnedClientStopTimeout(t *testing.T) {
	fixture := newInspectionWorkerTimeoutFixture(t)
	// Startup may finish normally; hold only the returned client's subsequent
	// stop-routing observation. Both calls use the same saved client options.
	fixture.release()
	startupObserver := fixture.options.Observer
	stopEntered, stopObserved := make(chan struct{}), make(chan struct{})
	stopReleased := make(chan struct{})
	releaseStop := sync.OnceFunc(func() { close(stopReleased) })
	var observations atomic.Int32
	fixture.options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") {
			return
		}
		switch observations.Add(1) {
		case 1:
			startupObserver(event)
		case 2:
			close(stopEntered)
			<-stopReleased
			close(stopObserved)
		}
	}
	ctx, cancel := context.WithDeadline(t.Context(), fixture.operation.Deadline())
	defer cancel()
	call := fixture.start(t, ctx)
	queuewindow.Wait(t, ctx, call.done, "worker startup before stop")
	if call.err != nil || call.client == nil {
		t.Fatalf("worker startup failed before stop timing could be tested: %v", call.err)
	}
	permit, _, permitErr := fixture.operation.ClaimStop(fixture.operation.Deadline())
	if permitErr != nil {
		t.Fatal(permitErr)
	}
	var stopped pueue.StopResult
	t.Cleanup(func() {
		releaseStop()
		cleanupContext, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), hanglimit.Duration)
		defer cancelCleanup()
		queuewindow.Wait(t, cleanupContext, stopObserved, "stop observer cleanup")
		if stopped.Pending != nil {
			queuewindow.Wait(t, cleanupContext, stopped.Pending.Done(), "stop command cleanup")
		}
	})

	// A client accidentally widened to the inspection timeout can return only
	// when this fault deadline expires. The original 25ms client must return
	// with a pending owner while the caller still has time remaining.
	stopContext, cancelStop := context.WithTimeout(ctx, inspectioncontract.AdmissionTimeout/2)
	defer cancelStop()
	var stopErr error
	stopped, stopErr = call.client.StopInspection(stopContext, permit, call.identity)
	if stopContext.Err() != nil {
		t.Errorf("inspection observation widened the returned client's stop timeout: %v", stopContext.Err())
	}
	queuewindow.Wait(t, ctx, stopEntered, "stop routing gate")
	assertInspectionWorkerTimeoutStop(t, stopped, stopErr)
	if got := observations.Load(); got != 2 {
		t.Errorf("stop observation overlapped or retried: status completions=%d want=2", got)
	}
	releaseStop()
	queuewindow.Wait(t, ctx, stopped.Pending.Done(), "stop routing completion")
	queuewindow.AssertResult(t, stopped.Pending)
}

type inspectionWorkerTimeoutFixture struct {
	root         string
	operation    *inspectionop.Operation
	options      pueue.Options
	entered      chan struct{}
	observerDone chan struct{}
	release      func()
}

type inspectionWorkerTimeoutCall struct {
	done     chan struct{}
	client   *pueue.Client
	identity queueprotocol.InspectionIdentity
	err      error
}

func newInspectionWorkerTimeoutFixture(t *testing.T) *inspectionWorkerTimeoutFixture {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := pollfixture.NewInspectionPollTestOperation(t, store, bound)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	pollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	released := make(chan struct{})
	fixture := &inspectionWorkerTimeoutFixture{
		root: store.Root, operation: operation,
		entered: make(chan struct{}), observerDone: make(chan struct{}),
		release: sync.OnceFunc(func() { close(released) }),
	}
	fixture.options = pueue.Options{
		Environment:        append(os.Environ(), "FAKE_LOG="+logPath, "FAKE_STATUS="+statusPath),
		ObservationTimeout: queuewindow.ObservationTimeout,
		Observer: func(event queueprotocol.CommandEvent) {
			if event.Stage != "completed" || !slices.Contains(event.Argv, "status") {
				return
			}
			// The real command has passed Wait and capture. Hold publication of
			// Pending.Done so the caller must use its intended observation window.
			close(fixture.entered)
			<-released
			close(fixture.observerDone)
		},
	}
	return fixture
}

func (fixture *inspectionWorkerTimeoutFixture) start(t *testing.T, ctx context.Context) *inspectionWorkerTimeoutCall {
	t.Helper()
	call := &inspectionWorkerTimeoutCall{done: make(chan struct{})}
	go func() {
		call.client, call.identity, call.err = inspectionclient.Reconcile(ctx, fixture.operation, fixture.operation.Request().Binding.Supervisor, fixture.options)
		close(call.done)
	}()
	t.Cleanup(func() {
		fixture.release()
		cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), hanglimit.Duration)
		defer cancel()
		queuewindow.Wait(t, cleanupContext, call.done, "worker cleanup")
		queuewindow.Wait(t, cleanupContext, fixture.observerDone, "status observer cleanup")
		if call.client != nil {
			if closeErr := call.client.CloseAfterPending(call.err); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	return call
}

func assertInspectionWorkerTimeoutStop(t *testing.T, result pueue.StopResult, stopErr error) {
	t.Helper()
	var inFlight *pueue.InFlightError
	if !errors.Is(stopErr, queueprotocol.ErrInFlight) || !errors.As(stopErr, &inFlight) || inFlight.Pending == nil || result.Pending != inFlight.Pending {
		t.Fatalf("stop did not retain its unfinished routing observation: result=%+v err=%v", result, stopErr)
	}
	if !result.Requested || !result.InFlight || result.Attempted || result.Acknowledged != nil {
		t.Fatalf("unfinished routing observation acquired stop authority: %+v", result)
	}
	if result.NumericTaskID == nil || *result.NumericTaskID != 7 {
		t.Fatalf("stop changed the worker's saved numeric target: %+v", result)
	}
	if _, done := result.Pending.Result(); done {
		t.Fatal("stop routing completed before its fixture gate was released")
	}
}
