package capturescenario

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/linkfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	"golang.org/x/sys/unix"
)

func CanceledWatchDoesNotBeginCaptureReplay(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, test := range []struct {
		name    string
		expired bool
	}{{"canceled", false}, {"deadline", true}} {
		t.Run(test.name, func(t *testing.T) {
			fixture, verification, capture, deps := Closed(t)
			observer, cancel := context.WithCancel(t.Context())
			want := context.Canceled
			if test.expired {
				cancel()
				observer, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
				want = context.DeadlineExceeded
			}
			cancel()
			var commands atomic.Int32
			deps.SupervisorOptions.Observer = func(queueprotocol.CommandEvent) { commands.Add(1) }
			err := workspacewatch.Watch(observer, fixture.Store, fixture.Resource, bind(deps), "", time.Second)
			if !errors.Is(err, want) || (test.expired && !errors.Is(err, workspace.ErrPending)) {
				t.Fatalf("already stopped observer began replay: %v", err)
			}
			if _, err = fixture.Resource.CaptureReceipt(t.Context(), capture.OperationID); !task.RecordAbsent(err) {
				t.Fatalf("already stopped observer published a capture receipt: %v", err)
			}
			if _, err = fixture.Resource.Reservation(t.Context()); err != nil {
				t.Fatalf("already stopped observer changed the reservation: %v", err)
			}
			if commands.Load() != 0 {
				t.Fatalf("already stopped observer contacted the supervisor %d times", commands.Load())
			}
			assertWorkspaceReplayRequestUnchanged(t, fixture.Store, verification)
			assertWorkspaceReplayRequestUnchanged(t, fixture.Store, capture)
		})
	}
}

type workspaceReplayObserverCancellation struct {
	faultfixture.BaseFaultInjector
	path   string
	cancel context.CancelFunc
	fired  bool
}

func (*workspaceReplayObserverCancellation) OnLockFileBarrier(string) error      { return nil }
func (*workspaceReplayObserverCancellation) OnLockParentDirBarrier(string) error { return nil }

// OnFlock cancels at the first acquisition of the reopened capture journal,
// whose open issues no barrier.
func (f *workspaceReplayObserverCancellation) OnFlock(path string, operation int) error {
	if path == f.path && operation != unix.LOCK_UN && !f.fired {
		f.fired = true
		f.cancel()
	}
	return nil
}

// closedUse is a workspace whose verification ended and whose capture has not
// been requested yet.
func closedUse(t *testing.T) (*recoveryfixture.RecoveryFixture, workspace.OperationRequest, usecontract.Reservation, workspacecase.Inputs) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	verification, subject, deps := workspaceVerificationRecoveryAuthorization(t, fixture)
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, verification.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = workspacecapture.RecordVerificationUse(t.Context(), fixture.Resource, reservation, operation); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	return fixture, verification, reservation, deps
}

func Closed(t *testing.T) (*recoveryfixture.RecoveryFixture, workspace.OperationRequest, workspace.OperationRequest, workspacecase.Inputs) {
	t.Helper()
	fixture, verification, reservation, deps := closedUse(t)
	capture := recoveryfixture.OpenRecoveryOperation(t, fixture, strings.Repeat("f", 32), workspace.OperationCapture, reservation.Subject)
	if _, err := fixture.Resource.AssociateOperation(t.Context(), obligationrecord.CapturePurpose(reservation.Sequence), capture.Request()); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, capture, workspaceclosure.OperationClosed)
	capturefixture.RecordRecoveredCaptureCandidate(t, fixture, capture)
	request := capture.Request()
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	fixture.Restart(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	return fixture, verification, request, deps
}

func ClosedVerificationCaptureSurvivesObserverCancellationDuringReplay(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture, verification, capture, deps := Closed(t)
	observer, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := &workspaceReplayObserverCancellation{
		path: filepath.Join(fixture.Store.Root, "workspace-operations", capture.OperationID, ".operation.lock"), cancel: cancel,
	}
	fixture.Store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	var commands atomic.Int32
	deps.SupervisorOptions.Observer = func(queueprotocol.CommandEvent) { commands.Add(1) }
	err := workspacecapture.ReconcileUse(observer, fixture.Store, fixture.Resource, bind(deps))
	if !fault.fired || observer.Err() != context.Canceled || err != nil {
		t.Fatalf("closed capture replay followed the observer cancellation: fired=%t observer=%v reconcile=%v", fault.fired, observer.Err(), err)
	}
	receipt, err := fixture.Resource.CaptureReceipt(t.Context(), capture.OperationID)
	if err != nil || receipt.Status != "captured" || receipt.Subject != capture.Subject {
		t.Fatalf("closed verification capture was not sealed: %+v, %v", receipt, err)
	}
	if _, err = fixture.Resource.Reservation(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("sealed capture retained its usage reservation: %v", err)
	}
	if commands.Load() != 0 {
		t.Fatalf("closed capture replay contacted the supervisor %d times", commands.Load())
	}
	assertWorkspaceReplayRequestUnchanged(t, fixture.Store, verification)
	assertWorkspaceReplayRequestUnchanged(t, fixture.Store, capture)
}

func CaptureReplaysReceiptBeforeAcceptingResult(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture, _, capture, deps := Closed(t)
	var commands atomic.Int32
	deps.SupervisorOptions.Observer = func(queueprotocol.CommandEvent) { commands.Add(1) }
	ctx := t.Context()
	reconcile := func(fault taskdir.FaultInjector) error {
		previous := fixture.Store.FaultInjector()
		fixture.Store.SetFaultInjector(fault)
		defer fixture.Store.SetFaultInjector(previous)
		return workspacecapture.ReconcileUse(ctx, fixture.Store, fixture.Resource, bind(deps))
	}
	reservation, err := fixture.Resource.Reservation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Only a missing receipt permits acceptance. Its failed result proof
	// must leave the reservation open and publish nothing.
	resultFault := pathproof.Result(capture.OperationID)
	if err = reconcile(resultFault); !errors.Is(err, prooferr.ErrUncertainDurability) || resultFault.Barriers.Load() != 1 {
		t.Fatalf("acceptance reached %d result proofs: %v", resultFault.Barriers.Load(), err)
	}
	requireCaptureReservationOpen(t, fixture.Resource, reservation)
	if _, err = fixture.Resource.CaptureReceipt(ctx, capture.OperationID); !task.RecordAbsent(err) {
		t.Fatalf("unproven result published a receipt: %v", err)
	}
	// Stop after the receipt link, before its directory barrier or closure.
	link := linkfault.New("capture-receipt-" + capture.OperationID + ".json")
	if err = reconcile(link); !errors.Is(err, prooferr.ErrUncertainDurability) || !link.DidFire() {
		t.Fatalf("receipt publication fired=%t: %v", link.DidFire(), err)
	}
	requireCaptureReservationOpen(t, fixture.Resource, reservation)
	receiptFault := &pathproof.Fault{
		Scope:   filepath.Join("workspaces", capture.WorkspaceID),
		Callers: []string{"/internal/workspace/resource.(*Resource).CaptureReceipt"},
	}
	if err = reconcile(receiptFault); !errors.Is(err, prooferr.ErrUncertainDurability) || receiptFault.Barriers.Load() != 1 {
		t.Fatalf("recovery reached %d receipt proofs: %v", receiptFault.Barriers.Load(), err)
	}
	requireCaptureReservationOpen(t, fixture.Resource, reservation)
	// Once a matching receipt is proven, the result is no longer an input.
	replayFault := pathproof.Result(capture.OperationID)
	if err = reconcile(replayFault); err != nil || replayFault.Barriers.Load() != 0 {
		t.Fatalf("receipt replay reached %d result proofs: %v", replayFault.Barriers.Load(), err)
	}
	closed, err := fixture.Resource.ReservationClosed(ctx, reservation.Sequence)
	if err != nil || closed.CaptureID != capture.OperationID || closed.Disposition != "captured" || commands.Load() != 0 {
		t.Fatalf("replay closed %+v after %d supervisor commands: %v", closed, commands.Load(), err)
	}
}

func requireCaptureReservationOpen(t *testing.T, resource *workspaceresource.Resource, reservation usecontract.Reservation) {
	t.Helper()
	if current, readErr := resource.Reservation(t.Context()); readErr != nil || current != reservation {
		t.Fatalf("capture failure changed the reservation: %+v, %v", current, readErr)
	}
	if _, readErr := resource.Release(t.Context()); !task.RecordAbsent(readErr) {
		t.Fatalf("capture failure authorized release: %v", readErr)
	}
}

func assertWorkspaceReplayRequestUnchanged(t *testing.T, store *taskdir.Store, request workspace.OperationRequest) {
	t.Helper()
	operation, err := workspaceoperation.LoadOperation(t.Context(), store, request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	after, err := controlrecord.MarshalCanonical(operation.Request())
	if closeErr := operation.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || string(before) != string(after) {
		t.Fatalf("capture finalization renewed or changed helper authorization: %v", err)
	}
}
