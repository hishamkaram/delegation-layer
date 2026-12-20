package inspectionresult_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestManagedInspectionDerivesSuccessFromWaitAndTermination(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), created.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	lifetimefixture.RecordManagedInspectionLifetimeExit(t, operation, lifetimerecord.LifetimeWorkerWaitSuccess, created.Add(3*time.Second))
	_, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || !succeeded {
		t.Fatalf("worker proof = succeeded %t, err %v", succeeded, err)
	}
}

func TestManagedInspectionRejectsExactUnqualifiedWorkerSuccess(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	lifetimefixture.RecordManagedExactInspectionUnqualifiedExit(
		t, operation, lifetimerecord.LifetimeWorkerWaitSuccess, lifetimerecord.LifetimeTerminationCompleted, created.Add(time.Second),
	)
	if _, _, err := operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unqualified successful worker error = %v, want evidence fault", err)
	}
}

func TestManagedInspectionNotStartedBudgetIsAdmissionExpiry(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	lifetimefixture.RecordManagedInspectionNotStarted(t, operation, lifetimerecord.LifetimeTerminationBudget, created.Add(2*time.Second))
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if result != nil || succeeded || !errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("not-started budget proof = result %#v, succeeded %t, err %v; want expiry", result, succeeded, err)
	}
}

func TestManagedInspectionProofRequiresReceipt(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	lifetimefixture.RecordManagedInspectionLifetimeExit(t, operation, lifetimerecord.LifetimeWorkerWaitExitError, created.Add(time.Second))
	if _, _, err := operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed exit without receipt error = %v, want missing receipt", err)
	}
}

func TestManagedInspectionWaitCanBecomeDurableAfterAdmissionDeadline(t *testing.T) {
	created := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - time.Second)
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), created.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	lifetimefixture.RecordManagedInspectionLifetimeExit(t, operation, lifetimerecord.LifetimeWorkerWaitSuccess, time.Now().UTC())
	_, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || !succeeded {
		t.Fatalf("late exact Wait = succeeded %t, err %v", succeeded, err)
	}
}

func TestManagedInspectionProofReadHonorsCancellation(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := operation.ReadWorkerResultContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled proof read error = %v, want context canceled", err)
	}
}

func TestManagedInspectionRejectsQueueObservationFallback(t *testing.T) {
	created := time.Now().UTC()
	_, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordWorkerExitContext(t.Context(), 42, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed queue fallback was accepted: %v", err)
	}
}
