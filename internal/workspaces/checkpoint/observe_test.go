package checkpoint

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// countingOperationRuntime is the unavailable runtime port that records each
// saved-supervisor open, the first step of every submission attempt.
type countingOperationRuntime struct {
	operationtest.UnavailableRuntime
	opened *[]supervisorref.SupervisorRef
}

func (r countingOperationRuntime) OpenSaved(ctx context.Context, store *taskdir.Store, ref supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	*r.opened = append(*r.opened, ref)
	return r.UnavailableRuntime.OpenSaved(ctx, store, ref, source)
}

func (f managedCheckpointFixture) observe(t *testing.T, opened *[]supervisorref.SupervisorRef) (checkpointdescription.CheckpointDescription, error) {
	t.Helper()
	deps := wssubmission.OperationOptions{Runtime: countingOperationRuntime{opened: opened}}
	return ObserveCheckpoint(t.Context(), f.Recovery.Store, deps, f.Operation.Request().OperationID)
}

func (f managedCheckpointFixture) holdUseOwner(t *testing.T) *taskdir.LifetimeOwnerLease {
	t.Helper()
	owner, err := f.Recovery.Resource.TryAcquireUseOwner(t.Context())
	t.Cleanup(func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

// requireUnsettled asserts C's reservation is still the active use, with no
// resource reference, submission or capture.
func (f managedCheckpointFixture) requireUnsettled(t *testing.T, opened []supervisorref.SupervisorRef) {
	t.Helper()
	if current, err := f.Recovery.Resource.Reservation(t.Context()); err != nil || current != f.Reservation {
		t.Fatalf("reservation = %+v, %v; want unchanged %+v", current, err, f.Reservation)
	}
	if ids, err := f.Recovery.Resource.OperationIDs(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("observation recorded a resource reference: %v, %v", ids, err)
	}
	if len(opened) != 0 {
		t.Fatalf("observation submitted work: %+v", opened)
	}
	f.requireNoCapture(t)
}

// receiptBytes is the canonical encoding of C's stored receipt.
func (f managedCheckpointFixture) receiptBytes(t *testing.T) string {
	t.Helper()
	receipt, err := f.Operation.CheckpointReceipt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireObservedCheckpointed(t *testing.T, description checkpointdescription.CheckpointDescription, err error, id string) {
	t.Helper()
	if err != nil || description.ID != id || description.State != checkpointcontract.CheckpointCheckpointed || !description.Usable {
		t.Fatalf("observed checkpoint = %+v, %v; want usable checkpointed %s", description, err, id)
	}
}

// requireRedrivenOnly asserts C's repaired reference and exactly one
// submission attempt of C's own request per observation, under the same
// reservation and without capture.
func (f managedCheckpointFixture) requireRedrivenOnly(t *testing.T, opened []supervisorref.SupervisorRef, observations int) {
	t.Helper()
	request := f.Operation.Request()
	if ids, err := f.Recovery.Resource.OperationIDs(t.Context()); err != nil || len(ids) != 1 || ids[0] != request.OperationID {
		t.Fatalf("resource reference after %d observations = %v, %v", observations, ids, err)
	}
	if len(opened) != observations || opened[observations-1] != request.Supervisor {
		t.Fatalf("submissions after %d observations = %+v; want one redrive of %+v each", observations, opened, request.Supervisor)
	}
	if current, err := f.Recovery.Resource.Reservation(t.Context()); err != nil || current != f.Reservation {
		t.Fatalf("reservation after %d observations = %+v, %v", observations, current, err)
	}
	f.requireNoCapture(t)
}

// TestObserveManagedCheckpointRepairsInterruptedAdmission starts from a
// reservation committed before RecordOperation and submission. Observation
// repairs the same request's reference and redrives only that request, with
// the same digest, deadline and reservation, on every observation.
func TestObserveManagedCheckpointRepairsInterruptedAdmission(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	request := fixture.Operation.Request()
	var opened []supervisorref.SupervisorRef
	for observation := 1; observation <= 2; observation++ {
		description, err := fixture.observe(t, &opened)
		if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, operationtest.ErrUnavailable) {
			t.Fatalf("observation %d = %v; want pending redrive of the same request", observation, err)
		}
		if description.ID != request.OperationID || description.State != checkpointdescription.CheckpointPending {
			t.Fatalf("observation %d description = %+v", observation, description)
		}
		fixture.requireRedrivenOnly(t, opened, observation)
	}
	reloaded, err := workspaceoperation.LoadOperation(t.Context(), fixture.Recovery.Store, request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reloaded.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if reloaded.Digest() != fixture.Operation.Digest() || !reloaded.Deadline().Equal(fixture.Operation.Deadline()) {
		t.Fatalf("redrive changed the request: %s %v", reloaded.Digest(), reloaded.Deadline())
	}
}

// TestObserveManagedCheckpointSettlesClosedHelper starts from a canonically
// closed helper with no receipt and an open reservation.
func TestObserveManagedCheckpointSettlesClosedHelper(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	checkpointtest.CloseLifetime(t, fixture.Recovery.Store, fixture.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, fixture.Operation, &fixture.Target) })
	var opened []supervisorref.SupervisorRef
	description, err := fixture.observe(t, &opened)
	requireObservedCheckpointed(t, description, err, fixture.Operation.Request().OperationID)
	fixture.requireSettled(t)
	if len(opened) != 0 {
		t.Fatalf("settling a closed helper submitted work: %+v", opened)
	}
}

// TestObserveManagedCheckpointSettlesQualifiedReceipt starts from a stored
// qualified receipt with an open Reservation: a receipt is creation
// authority, not proof that the reservation closed.
func TestObserveManagedCheckpointSettlesQualifiedReceipt(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	checkpointtest.CloseLifetime(t, fixture.Recovery.Store, fixture.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, fixture.Operation, &fixture.Target) })
	if _, err := qualification.QualifyCheckpoint(t.Context(), fixture.Recovery.Store, fixture.Operation); err != nil {
		t.Fatal(err)
	}
	stored := fixture.receiptBytes(t)
	var opened []supervisorref.SupervisorRef
	description, err := fixture.observe(t, &opened)
	requireObservedCheckpointed(t, description, err, fixture.Operation.Request().OperationID)
	fixture.requireSettled(t)
	if fixture.receiptBytes(t) != stored {
		t.Fatal("settlement rewrote the stored receipt")
	}
	if len(opened) != 0 {
		t.Fatalf("settling a qualified receipt submitted work: %+v", opened)
	}
}

// TestObserveManagedCheckpointContentionKeepsQualification holds the use
// owner: observation qualifies C but neither waits nor settles; the free
// owner's next observation settles the same reservation.
func TestObserveManagedCheckpointContentionKeepsQualification(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	checkpointtest.CloseLifetime(t, fixture.Recovery.Store, fixture.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, fixture.Operation, &fixture.Target) })
	owner := fixture.holdUseOwner(t)
	var opened []supervisorref.SupervisorRef
	description, err := fixture.observe(t, &opened)
	requireObservedCheckpointed(t, description, err, fixture.Operation.Request().OperationID)
	fixture.requireUnsettled(t, opened)
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	description, err = fixture.observe(t, &opened)
	requireObservedCheckpointed(t, description, err, fixture.Operation.Request().OperationID)
	fixture.requireSettled(t)
}

// settleThenReserveLaterUse settles C under the use owner, releases it, and
// reserves another use B, which has no operation record.
func (f managedCheckpointFixture) settleThenReserveLaterUse(t *testing.T) usecontract.Reservation {
	t.Helper()
	store, resource := f.Recovery.Store, f.Recovery.Resource
	checkpointtest.CloseLifetime(t, store, f.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, f.Operation, &f.Target) })
	owner := f.holdUseOwner(t)
	if err := wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}
	later := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("4", 32), SHA256: taskdigest.ComputeSHA256([]byte("later use"))}
	reservation, err := resource.Reserve(t.Context(), later)
	if err != nil {
		t.Fatal(err)
	}
	return reservation
}

// requireLaterUseUntouched asserts B stays the active use with no capture,
// added resource reference or submission.
func (f managedCheckpointFixture) requireLaterUseUntouched(t *testing.T, reservation usecontract.Reservation, opened []supervisorref.SupervisorRef) {
	t.Helper()
	resource := f.Recovery.Resource
	if current, err := resource.Reservation(t.Context()); err != nil || current != reservation {
		t.Fatalf("later use = %+v, %v; want unchanged %+v", current, err, reservation)
	}
	if _, err := resource.CaptureObligation(t.Context(), reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("observation reconciled the later use: %v", err)
	}
	if _, err := resource.AssociatedOperation(t.Context(), obligationrecord.CapturePurpose(reservation.Sequence)); !task.RecordAbsent(err) {
		t.Fatalf("observation scheduled the later use's capture: %v", err)
	}
	if ids, err := resource.OperationIDs(t.Context()); err != nil || len(ids) != 1 {
		t.Fatalf("observation changed resource references: %v, %v", ids, err)
	}
	if len(opened) != 0 {
		t.Fatalf("observation submitted work: %+v", opened)
	}
}

// TestObserveSettledManagedCheckpointLeavesLaterUseAlone settles C, then
// reserves another use B. Observing C reads its history and never reconciles
// B, whether B's owner is free or held.
func TestObserveSettledManagedCheckpointLeavesLaterUseAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		held bool
	}{{"owner-free", false}, {"owner-held", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
			reservation := fixture.settleThenReserveLaterUse(t)
			if tc.held {
				fixture.holdUseOwner(t)
			}
			var opened []supervisorref.SupervisorRef
			description, err := fixture.observe(t, &opened)
			requireObservedCheckpointed(t, description, err, fixture.Operation.Request().OperationID)
			fixture.requireLaterUseUntouched(t, reservation, opened)
		})
	}
}

// newForgedManagedCheckpoint reserves C's operation ID with another digest.
func newForgedManagedCheckpoint(t *testing.T) managedCheckpointFixture {
	t.Helper()
	recovery := recoveryfixture.NewRecoveryFixture(t)
	source, checkout := checkpointfixture.ManagedCheckpointFixture(t, recovery.Resource)
	selection := workspace.CheckpointSelection{Kind: workspace.CheckpointManaged}
	operation := checkpointtest.OpenCreation(t, recovery.Store, checkpointtest.ReservedID, recovery.Resource.Request().WorkspaceID, selection, time.Now().Add(time.Hour))
	forged := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operation.Request().OperationID, SHA256: taskdigest.ComputeSHA256([]byte("forged"))}
	reservation, err := recovery.Resource.Reserve(t.Context(), forged)
	if err != nil {
		t.Fatal(err)
	}
	return managedCheckpointFixture{
		Recovery: recovery, Operation: operation, Reservation: reservation,
		Target: checkpointcontract.CheckpointTarget{Source: source, CheckoutRoot: checkout.CheckoutPath, AdminDir: checkout.AdminDir},
	}
}

// TestObserveManagedCheckpointRefusesForgedReservationDigest reserves C's ID
// with another digest. The binding is refused before any effect, whether the
// use owner is free or held: observation never skips it as an unrelated use
// or hides it behind owner contention and pending metadata.
func TestObserveManagedCheckpointRefusesForgedReservationDigest(t *testing.T) {
	for _, tc := range []struct {
		name string
		held bool
	}{{"owner-free", false}, {"owner-held", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newForgedManagedCheckpoint(t)
			if tc.held {
				fixture.holdUseOwner(t)
			}
			var opened []supervisorref.SupervisorRef
			_, err := fixture.observe(t, &opened)
			checkpointtest.RequireConcreteFault(t, "forged reservation digest", err, task.ErrEvidenceFault)
			fixture.requireUnsettled(t, opened)
		})
	}
}

// TestObserveManagedCheckpointCorruptReservationIsAFault corrupts C's active
// reservation record: an unreadable reservation is never clean settlement.
func TestObserveManagedCheckpointCorruptReservationIsAFault(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	if fixture.Reservation.Sequence != 1 {
		t.Fatalf("fixture reservation sequence = %d, want 1", fixture.Reservation.Sequence)
	}
	fixture.Recovery.CorruptResourceRecord(t, "use-"+strings.Repeat("0", 19)+"1.json")
	var opened []supervisorref.SupervisorRef
	_, err := fixture.observe(t, &opened)
	if err == nil || wspending.PendingError(err) {
		t.Fatalf("corrupt reservation = %v; want a concrete fault", err)
	}
	if ids, idErr := fixture.Recovery.Resource.OperationIDs(t.Context()); idErr != nil || len(ids) != 0 || len(opened) != 0 {
		t.Fatalf("corrupt reservation was settled: %v, %v, %+v", ids, idErr, opened)
	}
}
