package outcome

import (
	"errors"
	"strings"
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	actionselection "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/selection"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// closeNativeWithFailedWait runs the production guardian over real records
// while a succeeded result exists, then records a worker Wait that failed. The
// closure is registered native, but its Wait cannot admit success.
func closeNativeWithFailedWait(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, live func()) {
	t.Helper()
	fixture := operationlife.GuardianWithRealRecords(t, store, operation)
	waitFailure := errors.New("injected worker Wait failure")
	fixture.SetWorkerWaitError(waitFailure)
	fixture.Hello(t)
	live()
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); !errors.Is(err, waitFailure) {
		t.Fatalf("guardian = %v, want the failed worker Wait reported", err)
	}
	proof, err := wsclosure.OperationClosed(t.Context(), operation)
	if err != nil {
		t.Fatal(err)
	}
	if proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative || proof.WorkerWaitAdmitsSuccess() {
		t.Fatalf("closure = %s admits success %t, want a registered native closure over a failed Wait", proof.Kind(), proof.WorkerWaitAdmitsSuccess())
	}
}

// A succeeded result paired with a failed native Wait never qualifies a
// checkpoint, and is unavailable rather than unlaunched (#254).
func TestCheckpointRefusesSuccessOverFailedNativeWait(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := checkpointtest.OrdinaryTarget()
	closeNativeWithFailedWait(t, store, operation, func() { checkpointtest.RecordWork(t, operation, &target) })

	if _, _, err := wsresult.AcceptedOperation(t.Context(), store, operation); !errors.Is(err, wsresult.ErrOperationResultUnavailable) {
		t.Fatalf("generic acceptance = %v, want result unavailable", err)
	}
	receipt, err := qualification.QualifyCheckpoint(t.Context(), store, operation)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Status != checkpointcontract.CheckpointUnavailable || receipt.ReasonCode != checkpointcontract.CheckpointResultUnavailable {
		t.Fatalf("checkpoint receipt = %+v, want result unavailable", receipt)
	}
	checkpointtest.RequireStoredReceipt(t, operation, receipt)
}

// The same rule holds for a non-checkpoint capture: its succeeded result is
// not accepted, and its action is not ranked a closed success.
func TestWorkspaceCaptureRefusesSuccessOverFailedNativeWait(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	operationID := strings.Repeat("d", 32)
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, operationID, workspace.OperationCapture, subject)
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	artifacts := []artifactcontract.Artifact{
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CapturePatchName, "patch\n"),
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CaptureNameStatusName, "M\x00file\x00"),
	}
	closeNativeWithFailedWait(t, fixture.Store, operation, func() {
		result := operationfixture.SucceededResult(operation)
		result.Artifacts = artifacts
		if recordErr := operation.RecordResult(t.Context(), result); recordErr != nil {
			t.Fatal(recordErr)
		}
	})
	accepted, _, err := wsresult.AcceptedOperation(t.Context(), fixture.Store, operation)
	if !errors.Is(err, wsresult.ErrOperationResultUnavailable) || accepted.OperationID != "" {
		t.Fatalf("generic acceptance = %+v, %v; want no result and result unavailable", accepted, err)
	}
	var description wsdescription.Description
	if err = DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &description); !errors.Is(err, wsresult.ErrOperationResultUnavailable) {
		t.Fatalf("describe = %v, want result unavailable", err)
	}
	if description.Operation != nil || description.ReasonCode != "operation_result_unavailable" {
		t.Fatalf("description operation = %+v reason = %q, want no rejected success projected", description.Operation, description.ReasonCode)
	}
	// The report of the same committed closure applies the same policy from
	// its records alone, with no barrier.
	probe := &operationtest.BarrierProbe{}
	operationtest.SetStoreFault(t, fixture.Store, probe)
	var report wsdescription.Description
	if err = wsdescription.DescribeOperationReport(t.Context(), fixture.Store, fixture.Resource, operationID, &report); !errors.Is(err, wsresult.ErrOperationResultUnavailable) {
		t.Fatalf("report = %v, want result unavailable", err)
	}
	probe.RequireNone(t, "operation report")
	if report.Operation != nil || report.ReasonCode != "operation_result_unavailable" {
		t.Fatalf("report operation = %+v reason = %q, want no rejected success projected", report.Operation, report.ReasonCode)
	}
	fixture.Store.SetFaultInjector(nil)
	state, err := actionselection.Rank(t.Context(), operation)
	if err != nil || state != actionselection.ClosedFailure {
		t.Fatalf("action rank = %v, %v; want a closed failure", state, err)
	}
}

// A stale succeeded result beside a closure that launched nothing never ranks
// as a success: ranking shares generic acceptance's launched-nothing rule.
func TestWorkspaceActionRankRefusesSuccessOverUnlaunchedClosure(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	operationID := strings.Repeat("f", 32)
	operation := operationtest.OpenWorkspaceHelper(t, fixture, operationID, workspace.OperationCapture, subject, time.Now().Add(-time.Minute))
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	result := operationfixture.SucceededResult(operation)
	result.Artifacts = []artifactcontract.Artifact{
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CapturePatchName, "patch\n"),
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CaptureNameStatusName, "M\x00file\x00"),
	}
	if err := operation.RecordResult(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsresult.AcceptedOperation(t.Context(), fixture.Store, operation); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("generic acceptance = %v, want launched nothing", err)
	}
	state, err := actionselection.Rank(t.Context(), operation)
	if err != nil || state != actionselection.ClosedFailure {
		t.Fatalf("action rank = %v, %v; want a closed failure", state, err)
	}
}

// A succeeded result whose artifact no longer validates is never projected:
// generic acceptance returns no result, so a description cannot publish the
// rejected success alongside its failure.
func TestDescribeOperationNeverProjectsSuccessWithInvalidArtifact(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	operationID := strings.Repeat("c", 32)
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, operationID, workspace.OperationCapture, subject)
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	artifacts := []artifactcontract.Artifact{
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CapturePatchName, "patch\n"),
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CaptureNameStatusName, "M\x00file\x00"),
	}
	closeNativeWithFailedWait(t, fixture.Store, operation, func() {
		result := operationfixture.SucceededResult(operation)
		result.Artifacts = artifacts
		if recordErr := operation.RecordResult(t.Context(), result); recordErr != nil {
			t.Fatal(recordErr)
		}
	})
	// The artifact changes after its digest was recorded.
	operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CapturePatchName, "tampered\n")

	accepted, _, err := wsresult.AcceptedOperation(t.Context(), fixture.Store, operation)
	if err == nil || accepted.OperationID != "" {
		t.Fatalf("generic acceptance = %+v, %v; want no result and an artifact failure", accepted, err)
	}
	var description wsdescription.Description
	if err = DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &description); err == nil {
		t.Fatal("describe accepted an operation whose artifact does not validate")
	}
	if description.Operation != nil {
		t.Fatalf("description operation = %+v, want no rejected success projected", description.Operation)
	}
}
