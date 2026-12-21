package inspectionproof

import (
	"errors"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	admissionworkerfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestManagedInspectionPreservesExactWorkerFailureWithoutCompletion(t *testing.T) {
	created := time.Now().UTC()
	_, operation := admissionworkerfixture.NewInspectionWorkerOperationWithExitProof(t, created, taskmeta.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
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
	admissionlifetimefixture.RecordManagedInspectionLifetimeExit(t, operation, lifetimerecord.LifetimeWorkerWaitExitError, created.Add(2*time.Second))
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || succeeded || result != nil {
		t.Fatalf("worker proof = result %#v, succeeded %t, err %v; want exact failure", result, succeeded, err)
	}
	evaluation, err := evaluateInspectionAdmission(t.Context(), operation)
	if err != nil || evaluation.decision != inspectionAdmissionUnavailable || !evaluation.recorded {
		t.Fatalf("admission evaluation = %#v, err %v; want durable unavailable", evaluation, err)
	}
}

func TestManagedInspectionPreservesNotStartedFailureWithoutWorker(t *testing.T) {
	created := time.Now().UTC()
	_, operation := admissionworkerfixture.NewInspectionWorkerOperationWithExitProof(t, created, taskmeta.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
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
	admissionlifetimefixture.RecordManagedInspectionNotStarted(t, operation, lifetimerecord.LifetimeTerminationRecovery, created.Add(2*time.Second))
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || succeeded || result != nil {
		t.Fatalf("not-started proof = result %#v, succeeded %t, err %v; want durable failure", result, succeeded, err)
	}
	evaluation, err := evaluateInspectionAdmission(t.Context(), operation)
	if err != nil || evaluation.decision != inspectionAdmissionUnavailable || !evaluation.recorded {
		t.Fatalf("not-started evaluation = %#v, err %v; want durable unavailable", evaluation, err)
	}
}

func TestManagedInspectionPreservesExactUnqualifiedWorkerFailure(t *testing.T) {
	created := time.Now().UTC()
	_, operation := admissionworkerfixture.NewInspectionWorkerOperationWithExitProof(t, created, taskmeta.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	if err := operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	admissionlifetimefixture.RecordManagedExactInspectionUnqualifiedExit(
		t, operation, lifetimerecord.LifetimeWorkerWaitExitError, lifetimerecord.LifetimeTerminationRecovery, created.Add(time.Second),
	)
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || succeeded || result != nil {
		t.Fatalf("unqualified failed worker proof = result %#v, succeeded %t, err %v; want durable failure", result, succeeded, err)
	}
	evaluation, err := evaluateInspectionAdmission(t.Context(), operation)
	if err != nil || evaluation.decision != inspectionAdmissionUnavailable || !evaluation.recorded {
		t.Fatalf("unqualified failed worker evaluation = %#v, err %v; want durable unavailable", evaluation, err)
	}
}

func TestManagedInspectionBudgetTerminationIsAdmissionExpiry(t *testing.T) {
	created := time.Now().UTC()
	_, operation := admissionworkerfixture.NewInspectionWorkerOperationWithExitProof(t, created, taskmeta.RunnerOwnershipCustom, inspectioncontract.WorkerExitProofGuardianWaitV1)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultExpired, nil, created.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	admissionlifetimefixture.RecordManagedInspectionLifetimeExitWithCause(
		t, operation, lifetimerecord.LifetimeWorkerWaitExitError, created.Add(3*time.Second), lifetimerecord.LifetimeTerminationBudget,
	)
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if result != nil || succeeded || !errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("budget worker proof = result %#v, succeeded %t, err %v; want admission expiry", result, succeeded, err)
	}
	evaluation, err := evaluateInspectionAdmission(t.Context(), operation)
	if evaluation.decision != inspectionAdmissionPending || evaluation.recorded || !errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("budget admission evaluation = %#v, err %v; want admission expiry", evaluation, err)
	}
}
