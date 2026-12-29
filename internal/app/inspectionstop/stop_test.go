package inspectionstop_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionstop"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestInspectionBudgetStopperRejectsClosedOperation(t *testing.T) {
	_, operation := workerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	if err := operation.Close(); err != nil {
		t.Fatal(err)
	}
	stopper := inspectionstop.New(operation, &pueue.Client{}, queueprotocol.InspectionIdentity{}, nil)
	if request, err := stopper.PrepareBudget(operation.Deadline()); request != nil || !prooferr.DecisionIs(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed operation: request=%v err=%v, want no request and evidence fault retaining os.ErrClosed", request, err)
	}
}

type inspectionLifetimeStub struct {
	terminated bool
}

func (*inspectionLifetimeStub) StartCommand(*exec.Cmd, func() error) error { return nil }
func (*inspectionLifetimeStub) FinishCommand(context.Context, *exec.Cmd) error {
	return nil
}

func (s *inspectionLifetimeStub) Terminate(context.Context) error {
	s.terminated = true
	return nil
}
func (*inspectionLifetimeStub) CloseTask(context.Context) error { return nil }

func TestInspectionBudgetStopperUsesGuardianWithoutClaimingQueueEnded(t *testing.T) {
	store, operation := workerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	lifetime := &inspectionLifetimeStub{}
	stopper := inspectionstop.New(operation, &pueue.Client{}, queueprotocol.InspectionIdentity{}, lifetime)
	request, err := stopper.PrepareBudget(operation.Deadline())
	if err != nil {
		t.Fatal(err)
	}
	if err = request(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !lifetime.terminated {
		t.Fatal("inspection deadline did not use the guardian lifetime")
	}
	var reply inspectioncontract.StopReplyRecord
	readInspectionWorkerRecord(t, store, operation.Request().TaskID, "stop-reply.json", &reply)
	if reply.NumericTaskID != 42 || reply.Action != "terminate" || !reply.Acknowledged {
		t.Fatalf("unexpected lifetime stop reply: %+v", reply)
	}
	control, err := store.OpenInspection(operation.Request().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var observation inspectioncontract.StopObservationRecord
	if err = controlfixture.Read(control, "stop-observation.json", &observation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guardian acknowledgment fabricated queue-ended observation: %v", err)
	}
}

type inspectionExpiryTimer struct {
	ch chan time.Time
}

func (t *inspectionExpiryTimer) C() <-chan time.Time { return t.ch }
func (*inspectionExpiryTimer) Stop() bool            { return true }

type inspectionExpiryClock struct {
	mu    sync.Mutex
	now   time.Time
	timer *inspectionExpiryTimer
}

func (c *inspectionExpiryClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *inspectionExpiryClock) NewTimer(time.Duration) execexpiry.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timer = &inspectionExpiryTimer{ch: make(chan time.Time, 1)}
	return c.timer
}

func (c *inspectionExpiryClock) expire(deadline time.Time) {
	c.mu.Lock()
	c.now = deadline
	timer := c.timer
	c.mu.Unlock()
	timer.ch <- deadline
}

type inspectionExpiryLifetime struct {
	terminated chan struct{}
	closed     chan struct{}
}

func (*inspectionExpiryLifetime) StartCommand(*exec.Cmd, func() error) error { return nil }
func (*inspectionExpiryLifetime) FinishCommand(context.Context, *exec.Cmd) error {
	return nil
}

func (l *inspectionExpiryLifetime) Terminate(context.Context) error {
	close(l.terminated)
	return nil
}

func (l *inspectionExpiryLifetime) CloseTask(context.Context) error {
	close(l.closed)
	return nil
}

func (l *inspectionExpiryLifetime) awaitTermination(t *testing.T, finished <-chan struct{}) {
	t.Helper()
	select {
	case <-l.terminated:
	case <-finished:
		select {
		case <-l.terminated:
		default:
			t.Fatal("inspection finished without lifetime termination")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("inspection did not terminate")
	}
}

func TestInspectionExpiryPersistsTerminationReplyBeforeLifetimeClose(t *testing.T) {
	created := time.Unix(100, 0).UTC()
	store, operation := workerfixture.NewInspectionWorkerOperation(t, created)
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	clock := &inspectionExpiryClock{now: created}
	lifetime := &inspectionExpiryLifetime{terminated: make(chan struct{}), closed: make(chan struct{})}
	stopper := inspectionstop.New(operation, &pueue.Client{}, queueprotocol.InspectionIdentity{}, lifetime)
	entered := make(chan struct{})
	type result struct{ workErr, stopErr error }
	done := make(chan result, 1)
	finished := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(hanglimit.Duration):
			t.Error("supervised inspection did not join")
		}
	})
	go func() {
		defer close(finished)
		workErr, stopErr := execution.RunSupervisedContext(ctx, operation.Deadline(), execution.SupervisedOptions{
			Clock: clock, Stopper: stopper, Lifetime: lifetime,
		}, func(scope execution.PreflightScope) error {
			close(entered)
			<-scope.Context().Done()
			return nil
		})
		done <- result{workErr: workErr, stopErr: stopErr}
	}()
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("inspection returned before work entry: %+v", got)
	case <-time.After(hanglimit.Duration):
		t.Fatal("inspection did not enter work")
	}
	clock.expire(operation.Deadline())
	lifetime.awaitTermination(t, finished)
	var got result
	select {
	case got = <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("inspection did not finish after termination")
	}
	if got.workErr == nil || got.stopErr != nil {
		t.Fatalf("expiry result work=%v stop=%v", got.workErr, got.stopErr)
	}
	select {
	case <-lifetime.closed:
	default:
		t.Fatal("supervised expiry returned before lifetime close")
	}
	var reply inspectioncontract.StopReplyRecord
	readInspectionWorkerRecord(t, store, operation.Request().TaskID, "stop-reply.json", &reply)
	if reply.NumericTaskID != 42 || reply.Action != "terminate" || !reply.Acknowledged {
		t.Fatalf("expiry did not persist guardian termination acknowledgment: %+v", reply)
	}
}

func TestRecordInspectionStopSeparatesAcknowledgmentFromEndedObservation(t *testing.T) {
	store, operation := workerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	if _, _, err := operation.ClaimStop(operation.Deadline()); err != nil {
		t.Fatal(err)
	}
	id := int64(42)
	acknowledged := true
	if err := inspectionstop.Record(context.Background(), operation, pueue.StopResult{NumericTaskID: &id, Action: "kill", Acknowledged: &acknowledged, ObservedState: queueprotocol.StateRunning}); err != nil {
		t.Fatal(err)
	}
	var reply inspectioncontract.StopReplyRecord
	readInspectionWorkerRecord(t, store, operation.Request().TaskID, "stop-reply.json", &reply)
	if reply.NumericTaskID != id || reply.Action != "kill" || !reply.Acknowledged {
		t.Fatalf("unexpected stop reply: %+v", reply)
	}
	if err := inspectionstop.Record(context.Background(), operation, pueue.StopResult{NumericTaskID: &id, ObservedState: queueprotocol.StateEnded}); err != nil {
		t.Fatal(err)
	}
	var observation inspectioncontract.StopObservationRecord
	readInspectionWorkerRecord(t, store, operation.Request().TaskID, "stop-observation.json", &observation)
	if observation.NumericTaskID != id || observation.State != "ended" {
		t.Fatalf("unexpected stop observation: %+v", observation)
	}
}

func readInspectionWorkerRecord(t *testing.T, store *taskdir.Store, taskID, name string, record any) {
	t.Helper()
	control, err := store.OpenInspection(taskID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = controlfixture.Read(control, name, record); err != nil {
		t.Fatal(err)
	}
}
