package admissionreplay

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/inspectionhold"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func MissingInspectionRecoveryRetainsAdmission(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture, reservation := inspectionhold.Reserve(t)
	operation := newWorkspaceAdmissionRecoveryOperation(t, fixture, reservation)
	ctx := t.Context()
	causeassert.Require(t, "missing recovery port", workspacecapture.ReconcileUse(ctx, fixture.Store, fixture.Resource, workspacesubmission.OperationOptions{}), task.ErrEvidenceFault)
	if _, err := fixture.Resource.ReservationClosed(ctx, reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("missing recovery port committed an aborted reservation: %v", err)
	}
	active, err := fixture.Resource.Reservation(ctx)
	if err != nil || active != reservation {
		t.Fatalf("missing recovery port changed the active reservation: %+v, %v", active, err)
	}
	if _, err = operation.ReadLifetimeUnlaunchedContext(ctx); !task.RecordAbsent(err) {
		t.Fatalf("missing recovery port fabricated unlaunched authority: %v", err)
	}

	// Enter through actual app composition: admission must fence this expired
	// inspection before the workspace coordinator can commit its abort.
	if err = workspacecapture.ReconcileUse(ctx, fixture.Store, fixture.Resource, bind(workspacecase.Inputs{})); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.ReadLifetimeUnlaunchedContext(ctx); err != nil {
		t.Fatalf("app-composed recovery did not publish the inspection fence: %v", err)
	}
	closed, err := fixture.Resource.ReservationClosed(ctx, reservation.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("app-composed recovery did not commit the abort: %+v, %v", closed, err)
	}
	if _, err = operation.ReadLifetimeTerminationContext(ctx); !task.RecordAbsent(err) {
		t.Fatalf("unlaunched inspection acquired false native termination: %v", err)
	}
}

func newWorkspaceAdmissionRecoveryOperation(t *testing.T, fixture *recoveryfixture.RecoveryFixture, reservation usecontract.Reservation) *inspectionop.Operation {
	t.Helper()
	attempt, err := fixture.Resource.ResolveAdmissionAttempt(t.Context(), reservation.Sequence, reservation.Subject)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := attempt.InspectionOperationID()
	if err != nil {
		t.Fatal(err)
	}
	request := supervisorfixtureinspection.NewInspectionRequest(t, fixture.Store)
	request.TaskID = reservation.Subject.ID
	request.Workspace = &taskworkspace.WorkspaceBinding{
		ID: fixture.Resource.Request().WorkspaceID, Reservation: reservation.Sequence,
		RequestSHA256: reservation.Subject.SHA256, BudgetNanos: int64(time.Minute),
	}
	digest := strings.Repeat("a", 64)
	binding := inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		RunnerOwnership: metarecord.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(fixture.Store.Root, digest, "/private/pueue.sock"),
	}
	created := time.Now().Add(-inspectioncontract.AdmissionTimeout - time.Second).UTC()
	operation, err := inspectionop.OpenOperationWithIdentityContext(t.Context(), fixture.Store, request, binding, identity, created)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}
