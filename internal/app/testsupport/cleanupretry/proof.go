package cleanupretry

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspaceretry"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"

	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// An explicit cleanup retry starts a fresh helper only for a proven result.
// When the closed helper ranks as a success and its second result proof then
// fails, the retry keeps that helper and reports the failure; a proven failed
// result still retries.
func CleanupRetryKeepsHelperWhoseResultProofFailed(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, kind := range []string{workspace.OperationRemove, workspace.OperationForget} {
		t.Run(kind+"/unproven success", func(t *testing.T) {
			// Ranking reads the result through its own proof, which succeeds;
			// only acceptance's result proof, the second one, fails.
			fault := &pathproof.Fault{Callers: []string{"/internal/workspaces/result.acceptedClosedWorkspaceOperation", "/internal/workspace/operation.(*Operation).Result"}}
			original, operationID, ids, adds, err := retryClosedCleanupHelper(t, bind, kind, "succeeded", fault)
			if fault.Barriers.Load() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("retry after %d failed acceptance result proofs = %v; want exactly that one failed proof", fault.Barriers.Load(), err)
			}
			if operationID != original || adds != 0 || len(ids) != 1 || ids[0] != original {
				t.Fatalf("retry after a failed result proof = operation %s, adds %d, operations %v; want only %s", operationID, adds, ids, original)
			}
		})
		t.Run(kind+"/proven failure", func(t *testing.T) {
			original, operationID, ids, adds, err := retryClosedCleanupHelper(t, bind, kind, "failed", nil)
			if !workspacepending.PendingError(err) || operationID == "" || operationID == original || adds != 1 || len(ids) != 2 {
				t.Fatalf("retry of a proven failure = operation %s, adds %d, operations %v, %v; want one fresh pending helper", operationID, adds, ids, err)
			}
		})
	}
}

// retryClosedCleanupHelper closes a cleanup helper with the given result, then
// runs the explicit retry with fault armed. It returns the original helper,
// the operation the retry reports, the workspace's operations and the
// supervisor adds.
func retryClosedCleanupHelper(t *testing.T, bind workspacecase.Bind, kind, status string, fault *pathproof.Fault) (original, operationID string, ids []string, adds int32, retryErr error) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	var added, enqueued atomic.Int32
	options := pueue.Options{Environment: os.Environ(), Observer: workspaceretry.Observer(&added, &enqueued)}
	request := workspaceretry.Request(t, fixture, kind)
	request.Supervisor = supervisor.Binding()
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	if kind == workspace.OperationForget {
		intent, err := fixture.Resource.ForgetIntent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fixture.Resource.AssociateOperation(t.Context(), workspacebinding.ForgetPurpose(intent), request); err != nil {
			t.Fatal(err)
		}
	} else if _, err := fixture.Resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
		SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, ID: request.Subject.ID, Discard: true, BudgetNanos: int64(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	result := workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: operation.Digest(), Status: status}
	if status == "failed" {
		result.ReasonCode = "fixture_failed"
	}
	if err := operation.RecordResult(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	deps := workspacecase.Inputs{RunnerExecutable: launchfixture.Executable(t), InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: options}
	if fault != nil {
		fault.Scope = filepath.Join("workspace-operations", request.OperationID)
		fixture.Store.SetFaultInjector(fault)
		t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	}
	if kind == workspace.OperationRemove {
		operationID = request.OperationID
		retryErr = workspacesettlement.ReconcileRemoval(t.Context(), fixture.Store, fixture.Resource, bind(deps), true)
	} else {
		operationID, _, retryErr = workspaceforget.ReconcileForgetOperation(t.Context(), fixture.Store, fixture.Resource, bind(deps), true, time.Minute)
	}
	fixture.Store.SetFaultInjector(nil)
	ids, err := fixture.Resource.OperationIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if kind == workspace.OperationRemove && len(ids) == 2 {
		operationID = ids[0]
		if operationID == request.OperationID {
			operationID = ids[1]
		}
	}
	return request.OperationID, operationID, ids, added.Load(), retryErr
}
