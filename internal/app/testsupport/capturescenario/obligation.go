package capturescenario

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func VerificationRecoversObligationAfterReservationCrash(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	request, subject, deps := workspaceVerificationRecoveryAuthorization(t, fixture)
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Restart(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	if err = workspacecapture.ReconcileUse(t.Context(), fixture.Store, fixture.Resource, bind(deps)); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("interrupted verification recovery = %v, want pending original operation", err)
	}
	obligation, err := fixture.Resource.CaptureObligation(t.Context(), reservation.Sequence)
	if err != nil || obligation.Predecessor == nil || *obligation.Predecessor != subject || obligation.BudgetNanos != fixture.Resource.Request().BudgetNanos {
		t.Fatalf("recovered verification obligation = %+v, error = %v", obligation, err)
	}
	loaded, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := loaded.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if loaded.Request().Deadline != request.Deadline || loaded.Digest() != subject.SHA256 {
		t.Fatal("recovery replaced the original verification authorization")
	}
	if receipt, receiptErr := loaded.Receipt(t.Context()); receiptErr != nil || receipt.NumericTaskID != 9 {
		t.Fatalf("recovery did not submit the exact authorized verification: %+v, %v", receipt, receiptErr)
	}
}

func workspaceVerificationRecoveryAuthorization(t *testing.T, fixture *recoveryfixture.RecoveryFixture) (workspace.OperationRequest, usecontract.Subject, workspacecase.Inputs) {
	t.Helper()
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("d", 32), workspace.OperationVerify,
		usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("e", 32), SHA256: taskdigest.ComputeSHA256([]byte("verification request"))})
	request.Arguments = []string{"/fixture/verify"}
	request.Supervisor = supervisor.Binding()
	request.WorkerExecutable = launchfixture.Executable(t)
	request.WorkerSHA256 = ""
	request.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	operation, err := workspaceoperation.OpenOperation(t.Context(), fixture.Store, request)
	if err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: request.OperationID, SHA256: operation.Digest()}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	deps := workspacecase.Inputs{InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: pueue.Options{}, Environment: os.Environ()}
	return request, subject, deps
}

func VerificationRecoveryRejectsAnotherResourceOrReservation(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "mismatched-reservation", true: "foreign-workspace"}[foreign], func(t *testing.T) { verifyWorkspaceVerificationRecoveryBinding(t, bind, foreign) })
	}
}

func verifyWorkspaceVerificationRecoveryBinding(t *testing.T, bind workspacecase.Bind, foreign bool) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("d", 32), workspace.OperationVerify,
		usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("e", 32), SHA256: taskdigest.ComputeSHA256([]byte("verification request"))})
	request.Arguments = []string{"/fixture/verify"}
	if foreign {
		request.WorkspaceID = strings.Repeat("f", 32)
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), fixture.Store, request)
	if err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: request.OperationID, SHA256: operation.Digest()}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	reserved := subject
	if !foreign {
		reserved.ID = strings.Repeat("e", 32)
	}
	reservation, err := fixture.Resource.Reserve(t.Context(), reserved)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	fixture.Restart(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	var commands atomic.Int32
	deps := workspacecase.Inputs{SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }}}
	err = workspacecapture.ReconcileUse(t.Context(), fixture.Store, fixture.Resource, bind(deps))
	causeassert.RequireAny(t, "invalid verification binding", err, task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	if commands.Load() != 0 {
		t.Fatalf("invalid verification binding reached scheduling: commands=%d err=%v", commands.Load(), err)
	}
}

func ObligationRecoveryRejectsUnknownAuthorization(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("e", 32), SHA256: taskdigest.ComputeSHA256([]byte("unknown authorization"))}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Restart(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	err = workspacecapture.ReconcileUse(t.Context(), fixture.Store, fixture.Resource, bind(workspacecase.Inputs{}))
	causeassert.Require(t, "unknown authorization", err, task.ErrEvidenceFault)
	if _, err = fixture.Resource.CaptureObligation(t.Context(), reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("unknown authorization created an obligation: %v", err)
	}
}
