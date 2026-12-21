package checkpoint

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	wsoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

type managedCheckpointFixture checkpointtest.Reserved

func (f managedCheckpointFixture) requireNoCapture(t *testing.T) {
	t.Helper()
	resource := f.Recovery.Resource
	if _, err := resource.CaptureObligation(t.Context(), f.Reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("checkpoint settlement read or created a capture obligation: %v", err)
	}
	if _, err := resource.AssociatedOperation(t.Context(), obligationrecord.CapturePurpose(f.Reservation.Sequence)); !task.RecordAbsent(err) {
		t.Fatalf("checkpoint settlement scheduled capture work: %v", err)
	}
	if latest, err := resource.LatestReservation(t.Context()); err != nil || latest != f.Reservation {
		t.Fatalf("checkpoint settlement created another reservation: %+v, %v", latest, err)
	}
}

// requireSettled asserts the checkpoint's own reservation closed as a
// completed operation, with its resource reference present and no capture.
func (f managedCheckpointFixture) requireSettled(t *testing.T) {
	t.Helper()
	resource := f.Recovery.Resource
	closed, err := resource.ReservationClosed(t.Context(), f.Reservation.Sequence)
	if err != nil || closed.Disposition != "operation-completed" || closed.CaptureID != "" {
		t.Fatalf("checkpoint reservation closure = %+v, %v", closed, err)
	}
	if _, err = resource.Reservation(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("settled checkpoint still holds the workspace: %v", err)
	}
	if ids, idErr := resource.OperationIDs(t.Context()); idErr != nil || len(ids) != 1 || ids[0] != f.Operation.Request().OperationID {
		t.Fatalf("missing resource reference was not repaired: %v, %v", ids, idErr)
	}
	f.requireNoCapture(t)
}

func TestManagedCheckpointSettlementRepairsReferenceAndClosesSameReservation(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	store, resource := fixture.Recovery.Store, fixture.Recovery.Resource
	checkpointtest.CloseLifetime(t, store, fixture.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, fixture.Operation, &fixture.Target) })
	if ids, err := resource.OperationIDs(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("fixture already indexed the checkpoint: %v, %v", ids, err)
	}
	recoveryfixture.RecoveryUseOwner(t, fixture.Recovery)
	if err := wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); err != nil {
		t.Fatal(err)
	}
	fixture.requireSettled(t)
	if receipt, receiptErr := fixture.Operation.CheckpointReceipt(t.Context()); receiptErr != nil || receipt.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("managed checkpoint receipt = %+v, %v", receipt, receiptErr)
	}
	description, err := wsdescription.Describe(t.Context(), resource)
	if err != nil || description.Capture != nil || description.State == "busy" {
		t.Fatalf("workspace after checkpoint = %+v, %v", description, err)
	}
	if err = wsoutcome.DescribeOperation(t.Context(), store, resource, fixture.Operation.Request().OperationID, &description); err != nil || description.Operation != nil || description.ReasonCode != "" {
		t.Fatalf("checkpoint operation projected a generic result: %+v, %v", description, err)
	}
	if err = wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); err != nil {
		t.Fatalf("settled checkpoint replay = %v", err)
	}
}

func TestManagedCheckpointSettlementRecordsUnavailableRecoveredSuccess(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	store, resource := fixture.Recovery.Store, fixture.Recovery.Resource
	checkpointtest.CloseLifetime(t, store, fixture.Operation, checkpointtest.RegisteredRecovered, func() { checkpointtest.RecordWork(t, fixture.Operation, &fixture.Target) })
	recoveryfixture.RecoveryUseOwner(t, fixture.Recovery)
	if err := wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); err != nil {
		t.Fatal(err)
	}
	receipt, err := fixture.Operation.CheckpointReceipt(t.Context())
	if err != nil || receipt.Status != checkpointcontract.CheckpointUnavailable || receipt.ReasonCode != checkpointcontract.CheckpointResultUnavailable {
		t.Fatalf("recovered managed checkpoint = %+v, %v", receipt, err)
	}
	if _, err = fixture.Operation.CheckpointCandidate(t.Context()); err != nil {
		t.Fatalf("unavailable checkpoint lost its candidate for cleanup: %v", err)
	}
	if err = wsoutcome.OperationOutcome(t.Context(), store, fixture.Operation); !strings.Contains(errorText(err), checkpointcontract.CheckpointResultUnavailable) {
		t.Fatalf("observed unavailable checkpoint = %v, want its reason as a failure", err)
	}
	fixture.requireNoCapture(t)
}

func TestManagedCheckpointSettlementRefusesTargetOutsideResourceProvenance(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	store, resource := fixture.Recovery.Store, fixture.Recovery.Resource
	wrong := fixture.Target
	wrong.CheckoutRoot += "-replaced"
	checkpointtest.CloseLifetime(t, store, fixture.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, fixture.Operation, &wrong) })
	recoveryfixture.RecoveryUseOwner(t, fixture.Recovery)
	if err := wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("checkpoint of another checkout = %v, want evidence fault", err)
	}
	if _, err := fixture.Operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("wrong target was qualified: %v", err)
	}
	if current, err := resource.Reservation(t.Context()); err != nil || current != fixture.Reservation {
		t.Fatalf("refused checkpoint lost its reservation: %+v, %v", current, err)
	}
}

func TestManagedCheckpointUnexpectedCaptureObligationRefusesBeforeCapture(t *testing.T) {
	fixture := managedCheckpointFixture(checkpointtest.NewReserved(t))
	store, resource := fixture.Recovery.Store, fixture.Recovery.Resource
	if err := resource.RecordCaptureObligation(t.Context(), fixture.Reservation, fixture.Reservation.Subject); err != nil {
		t.Fatal(err)
	}
	recoveryfixture.RecoveryUseOwner(t, fixture.Recovery)
	if err := wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("capture obligation for a checkpoint = %v, want refusal", err)
	}
	if _, err := resource.AssociatedOperation(t.Context(), obligationrecord.CapturePurpose(fixture.Reservation.Sequence)); !task.RecordAbsent(err) {
		t.Fatalf("refused obligation still scheduled capture: %v", err)
	}
	if _, err := fixture.Operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("refused obligation qualified the checkpoint: %v", err)
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
