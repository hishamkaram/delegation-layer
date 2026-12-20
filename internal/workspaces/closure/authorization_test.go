package closure_test

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

func TestExpiredWorkspaceOperationSealsUnlaunchedWithoutNativeEvidence(t *testing.T) {
	store, operation := operationfixture.NewOperationDeadline(t, time.Now().Add(-time.Second))
	requestBefore, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil {
		t.Fatal(err)
	}
	permit, err := operation.SubmissionPermit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	proof, err := workspaceclosure.OperationClosed(t.Context(), operation)
	if err != nil || proof.UnlaunchedSHA256() == "" || proof.TerminationSHA256() != "" || proof.WorkerWaitSHA256() != "" {
		t.Fatalf("unlaunched operation received synthetic native evidence: %+v, %v", proof, err)
	}
	if err = operation.RecordReceipt(t.Context(), 1); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("late receipt bypassed launch fence: %v", err)
	}
	if _, err = operation.SubmissionPermit(t.Context()); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("closed operation granted another submission: %v", err)
	}
	if _, _, err = workspaceresult.AcceptedOperation(t.Context(), store, operation); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("unlaunched operation became successful worker output: %v", err)
	}
	requestAfter, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil || string(requestBefore) != string(requestAfter) {
		t.Fatalf("fencing renewed operation request/deadline: %v", err)
	}
}

func TestWorkspaceCleanupAuthorizationDoesNotSealExpiredOperation(t *testing.T) {
	_, operation := operationfixture.NewOperationDeadline(t, time.Now().Add(-time.Second))
	if err := workspacesupervisor.ReconcileEndedWorkspaceOperation(t.Context(), operation, queuestatus.Job{}); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("cleanup inspection created its own closure authority: %v", err)
	}
	if _, err := operation.ReadLifetimeUnlaunchedContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("cleanup inspection changed the operation journal: %v", err)
	}
	proof, err := workspaceclosure.OperationClosed(t.Context(), operation)
	if err != nil || proof.UnlaunchedSHA256() == "" {
		t.Fatalf("coordinator could not seal the same expired operation: %+v, %v", proof, err)
	}
	if err = workspacesupervisor.ReconcileEndedWorkspaceOperation(t.Context(), operation, queuestatus.Job{}); err != nil {
		t.Fatalf("cleanup did not accept an already recorded no-launch proof: %v", err)
	}
}

func TestWorkspaceReceiptReplayAfterFenceDoesNotAuthorizeNewWork(t *testing.T) {
	_, operation := operationfixture.NewOperationDeadline(t, time.Now().Add(-time.Second))
	if err := operation.RecordReceipt(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceclosure.OperationClosed(t.Context(), operation); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordReceipt(t.Context(), 7); err != nil {
		t.Fatalf("exact receipt readback was rejected after closure: %v", err)
	}
	if err := operation.RecordReceipt(t.Context(), 8); err == nil {
		t.Fatal("closed operation changed its numeric receipt")
	}
	if _, err := operation.SubmissionPermit(t.Context()); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("receipt replay authorized a new submission: %v", err)
	}
	receipt, err := operation.Receipt(t.Context())
	if err != nil || receipt.NumericTaskID != 7 {
		t.Fatalf("receipt replay replaced the immutable receipt: %+v %v", receipt, err)
	}
}

func TestWorkspaceGuardianRequiresExactWorkerWaitBeforeAcceptance(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	fixture := operationlife.GuardianWithRealRecords(t, store, operation)
	fixture.Hello(t)
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	if _, err := workspaceclosure.OperationClosed(t.Context(), operation); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("accepted scope closure before managed worker Wait: %v", err)
	}
	_, permitErr := operation.SubmissionPermit(t.Context())
	if !errors.Is(permitErr, task.ErrTerminalTask) || !errors.Is(workspacesubmission.LaunchPermissionError(permitErr), workspace.ErrPending) {
		t.Fatalf("scope-close scheduling race was not pending: %v", permitErr)
	}
	receiptErr := operation.RecordReceipt(t.Context(), 1)
	if !errors.Is(receiptErr, task.ErrTerminalTask) || !errors.Is(workspacesubmission.LaunchPermissionError(receiptErr), workspace.ErrPending) {
		t.Fatalf("scope-close receipt race was not pending: %v", receiptErr)
	}
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); err != nil {
		t.Fatal(err)
	}
	proof, err := workspaceclosure.OperationClosed(t.Context(), operation)
	if err != nil {
		t.Fatal(err)
	}
	if proof.TerminationSHA256() == "" || proof.WorkerWaitSHA256() == "" {
		t.Fatal("closure did not bind both canonical proofs")
	}
	registration, err := operation.ReadLifetimeRegistrationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if registration.OwnerKind != lifetimerecord.LifetimeOwnerWorkspace || registration.OwnerSHA256 != operation.Digest() {
		t.Fatalf("guardian used wrong state owner: %+v", registration)
	}
}

func TestWorkspaceOperationResultCannotGrantLifetimeClosure(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	artifacts := []artifactcontract.Artifact{{Name: "diff.patch", SHA256: taskdigest.ComputeSHA256(nil)}, {Name: "name-status.z", SHA256: taskdigest.ComputeSHA256(nil)}}
	if err := operation.RecordResult(t.Context(), workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(), Status: "succeeded", Artifacts: artifacts}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := workspaceresult.AcceptedOperation(t.Context(), store, operation); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("worker candidate replaced guardian authority: %v", err)
	}
}

func TestWorkspaceOperationGuardNeverGrantsASecondSubmission(t *testing.T) {
	_, operation := operationfixture.NewOperation(t)
	permit, err := operation.SubmissionPermit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = permit.ConsumeInspectionSubmission(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("permit consumed twice: %v", err)
	}
	if _, err = operation.SubmissionPermit(t.Context()); err == nil {
		t.Fatal("existing guard granted another submit")
	}
}
