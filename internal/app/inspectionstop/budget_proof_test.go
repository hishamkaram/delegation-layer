package inspectionstop_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	workerproof "github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/testsupport"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionstop"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A stop claim can fail releasing its operation lock after the stop request
// has committed. Count any new journal transaction started during settlement:
// the held exclusive lock would make this worker wait for its own deferred Close.
type inspectionStopFault struct {
	faultfixture.BaseFaultInjector
	record            string
	refuse, refused   bool
	unlock, cleanup   bool
	linked, settling  bool
	unlocks, attempts int
}

func (f *inspectionStopFault) OnLink(_, dest string) error {
	if f.refuse && filepath.Base(dest) == f.record {
		f.refused = true
		return unix.EIO
	}
	return nil
}

func (*inspectionStopFault) OnLockFileBarrier(string) error      { return nil }
func (*inspectionStopFault) OnLockParentDirBarrier(string) error { return nil }

func (f *inspectionStopFault) OnAfterLinkDirBarrier(dest string) error {
	if filepath.Base(dest) == f.record {
		f.linked = true
	}
	return nil
}

func (f *inspectionStopFault) OnCleanupDestination(dest, _ string) error {
	if f.cleanup && filepath.Base(dest) == f.record {
		return fmt.Errorf("hidden-stop-data: %w", unix.EACCES)
	}
	return nil
}

func (f *inspectionStopFault) OnFlock(path string, op int) error {
	if f.settling && filepath.Base(path) == ".maintenance.lock" && op&unix.LOCK_SH != 0 {
		f.attempts++
	}
	if f.linked && filepath.Base(path) == ".operation.lock" && op == unix.LOCK_UN {
		f.unlocks++
		if f.unlock && f.unlocks == 1 {
			return unix.EIO
		}
	}
	return nil
}

type inspectionStopLifetime struct {
	inspectionLifetimeStub
	err error
}

func (l *inspectionStopLifetime) Terminate(context.Context) error {
	l.terminated = true
	return l.err
}

func TestInspectionExpiryDoesNotSettleOverRetainedStopLock(t *testing.T) {
	for name, fault := range map[string]*inspectionStopFault{
		"unlock":              {record: "stop-request.json", unlock: true},
		"unlock-with-cleanup": {record: "stop-request.json", unlock: true, cleanup: true},
		"refused":             {record: "stop-request.json", refuse: true},
		"cleanup":             {record: "stop-request.json", cleanup: true},
		"reply-unlock":        {record: "stop-reply.json", unlock: true},
		"reply-cleanup":       {record: "stop-reply.json", cleanup: true},
		"termination":         {},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkInspectionExpiryStop(t, fault)
			})
		})
	}
}

func checkInspectionExpiryStop(t *testing.T, fault *inspectionStopFault) {
	t.Helper()
	created := time.Now().UTC()
	store, op := workerfixture.NewInspectionWorkerOperation(t, created)
	if err := op.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	permit, err := op.ClaimStart(created)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), op.Deadline())
	defer cancel()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	workErr, stopErr := runInspectionUntilExpiry(t, op, fault)
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("worker observation still live after expiry: %v", ctx.Err())
	}
	fault.settling = true
	start := time.Now()
	var diagnostics []error
	settled := inspectionresult.SettleFailure(ctx, op, workErr, stopErr, func(err error) { diagnostics = append(diagnostics, err) })
	fault.settling = false
	checkStopCleanupDiagnostic(t, fault, diagnostics)
	if inspectionresult.Stage(settled, "") != "stop-inspection" || errors.Is(settled, prooferr.ErrUncertainDurability) {
		t.Errorf("settling stop fault: stop=%v stage=%v", stopErr, settled)
	}
	if fault.unlock || fault.refuse {
		if fault.attempts != 0 {
			t.Errorf("settlement after stop fault: attempts=%d elapsed=%v", fault.attempts, time.Since(start))
		}
		workerproof.RequireNoCompletion(t, store, op.Request().TaskID)
		checkInspectionStopRetry(t, store, op, fault)
		return
	}
	result, _, err := op.ReadCompleted()
	if err != nil || result.Reason != inspectioncontract.ResultExpired || len(result.Facts) != 0 {
		t.Fatalf("expired settlement: result=%+v err=%v", result, err)
	}
}

func checkStopCleanupDiagnostic(t *testing.T, fault *inspectionStopFault, diagnostics []error) {
	t.Helper()
	if !fault.cleanup {
		if len(diagnostics) != 0 {
			t.Errorf("unexpected cleanup diagnostic: %v", diagnostics)
		}
		return
	}
	if len(diagnostics) != 1 {
		t.Fatalf("expected one stop cleanup diagnostic, got %v", diagnostics)
	}
	message := diagnostics[0].Error()
	if !strings.Contains(message, "task.ErrStageCleanup") || !strings.Contains(message, fmt.Sprintf("errno:%d", unix.EACCES)) || strings.Contains(message, "hidden-stop-data") {
		t.Errorf("unsafe or incomplete cleanup diagnostic: %q", message)
	}
}

func runInspectionUntilExpiry(t *testing.T, op *inspectionop.Operation, fault *inspectionStopFault) (error, error) {
	t.Helper()
	lifetime := &inspectionStopLifetime{}
	if fault.record == "" {
		lifetime.err = unix.EIO
	}
	stopper := inspectionstop.New(op, &pueue.Client{}, queueprotocol.InspectionIdentity{}, lifetime)
	workErr, stopErr := execution.RunSupervised(op.Deadline(), execution.SupervisedOptions{
		Stopper: stopper, Lifetime: lifetime,
	}, func(scope execution.PreflightScope) error {
		<-scope.Context().Done()
		return nil
	})
	wantTermination := fault.record != "stop-request.json"
	wantIO := fault.unlock || fault.refuse || lifetime.err != nil
	wantLinked := fault.record != "" && !fault.refuse
	if workErr == nil || lifetime.terminated != wantTermination ||
		fault.linked != wantLinked || fault.refused != fault.refuse || errors.Is(stopErr, unix.EIO) != wantIO ||
		errors.Is(stopErr, task.ErrStageCleanup) != fault.cleanup || errors.Is(stopErr, unix.EACCES) != fault.cleanup {
		t.Fatalf("expiry: linked=%t refused=%t terminated=%t work=%v stop=%v", fault.linked, fault.refused, lifetime.terminated, workErr, stopErr)
	}
	return workErr, stopErr
}

func checkInspectionStopRetry(t *testing.T, store *taskdir.Store, op *inspectionop.Operation, fault *inspectionStopFault) {
	t.Helper()
	id := op.Request().IdentityID()
	if err := op.Close(); err != nil || fault.unlock && fault.unlocks != 2 {
		t.Fatalf("release stop lock: unlocks=%d err=%v", fault.unlocks, err)
	}
	store.SetFaultInjector(nil)
	retry, err := inspectionop.LoadOperationContext(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := retry.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, record, err := retry.ClaimStop(retry.Deadline())
	if fault.refuse {
		if permit == nil || err != nil || record.NumericTaskID != 42 {
			t.Fatalf("clean stop after refusal: permit=%t target=%d err=%v", permit != nil, record.NumericTaskID, err)
		}
		return
	}
	if permit != nil || !errors.Is(err, inspectioncontract.ErrStopAlreadyClaimed) || record.NumericTaskID != 42 {
		t.Fatalf("replay returned permit=%v target=%d err=%v", permit != nil, record.NumericTaskID, err)
	}
}

// Budget expiry whose stop claim cannot prove its receipt ends the run with
// uncertain durability. Even when the proof failure was transient, the worker
// publishes no expired completion beside it, so the failure is not hidden;
// once the proof succeeds the stop is claimed and the expired result sealed.
func TestInspectionBudgetStopProofFailurePublishesNoCompletion(t *testing.T) {
	created := time.Unix(100, 0).UTC()
	store, operation := workerfixture.NewInspectionWorkerOperation(t, created)
	startPermit, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(startPermit.Consume(), operation.RecordReceipt(42)); err != nil {
		t.Fatal(err)
	}
	clock := &inspectionExpiryClock{now: created}
	lifetime := &inspectionExpiryLifetime{terminated: make(chan struct{}), closed: make(chan struct{})}
	stopper := inspectionstop.New(operation, &pueue.Client{}, queueprotocol.InspectionIdentity{}, lifetime)
	entered := make(chan struct{})
	type result struct{ workErr, stopErr error }
	done := make(chan result, 1)
	go func() {
		workErr, stopErr := execution.RunSupervisedContext(t.Context(), operation.Deadline(), execution.SupervisedOptions{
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
	case <-time.After(hanglimit.Duration):
		t.Fatal("inspection did not enter work")
	}
	fault := &workerproof.FailingProofs{}
	store.SetFaultInjector(fault)
	clock.expire(operation.Deadline())
	var got result
	select {
	case got = <-done:
	case <-time.After(hanglimit.Duration):
		store.SetFaultInjector(nil)
		t.Fatal("inspection did not finish after expiry")
	}
	// The proof failure was transient: settlement itself could publish.
	store.SetFaultInjector(nil)
	ctx := context.WithoutCancel(t.Context())
	settled := inspectionresult.SettleFailure(ctx, operation, got.workErr, got.stopErr, func(error) {})
	if !errors.Is(got.stopErr, prooferr.ErrUncertainDurability) || fault.Calls == 0 {
		t.Fatalf("fixture did not fail the stop claim's proof: work=%v stop=%v proofs=%d", got.workErr, got.stopErr, fault.Calls)
	}
	workerproof.RequireUnprovenStage(t, settled, "stop-inspection")
	workerproof.RequireNoCompletion(t, store, operation.Request().TaskID)

	if _, _, err = operation.ClaimStop(operation.Deadline()); err != nil {
		t.Fatalf("stop claim after the proof: %v", err)
	}
	if err = inspectionresult.SettleFailure(ctx, operation, got.workErr, nil, func(error) {}); inspectionresult.Stage(err, "") != "run-inspection" || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("settlement after the proof = %v", err)
	}
	var sealed inspectioncontract.ResultRecord
	readInspectionWorkerRecord(t, store, operation.Request().TaskID, "result.json", &sealed)
	if sealed.Reason != inspectioncontract.ResultExpired {
		t.Fatalf("settled result = %s, want expired", sealed.Reason)
	}
}
