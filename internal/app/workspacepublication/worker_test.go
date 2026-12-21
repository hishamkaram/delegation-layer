package workspacepublication_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/unexpectedexpiry"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"

	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

// A worker whose resource-request proof failed after start has no verdict:
// it publishes neither a diagnostic nor a result, so no failure is accepted.
func TestWorkspaceWorkerPublishesNoFailureAfterFailedProof(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	operationID := strings.Repeat("7e", 16)
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: taskdigest.ComputeSHA256([]byte("verification " + operationID))}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, operationID, workspace.OperationVerify, subject)
	request.Arguments = []string{"/usr/bin/true"}
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	if created, err := operation.Claim(t.Context(), "start.json"); err != nil || !created {
		t.Fatalf("worker start claim = %v, %v", created, err)
	}
	fault := &pathproof.Fault{Scope: filepath.Join("workspaces", fixture.Resource.Request().WorkspaceID)}
	fixture.Store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	workErr, stopErr := execution.RunSupervised(operation.Deadline(), execution.SupervisedOptions{Stopper: unexpectedexpiry.Stopper{}}, func(scope execution.PreflightScope) error {
		_, actionErr := workspaceworker.RunAction(scope, fixture.Store, operation, os.Environ())
		return actionErr
	})
	err := workspacepublication.Failure(t.Context(), fixture.Store, operation, errors.Join(workErr, stopErr))
	fixture.Store.SetFaultInjector(nil)
	if fault.Barriers.Load() == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("worker failure after %d resource barriers = %v; want the failed proof", fault.Barriers.Load(), err)
	}
	diagnostic := filepath.Join(workspaceoperation.ScratchPath(fixture.Store.Root, operationID), workspace.FailureDiagnosticName)
	if _, statErr := os.Lstat(diagnostic); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed proof published a diagnostic: %v", statErr)
	}
	if result, resultErr := operation.Result(t.Context()); !task.RecordAbsent(resultErr) {
		t.Fatalf("failed proof published a result: %+v, %v", result, resultErr)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	_, _, acceptErr := workspaceresult.AcceptedOperation(t.Context(), fixture.Store, operation)
	var failure *workspaceresult.OperationError
	if errors.As(acceptErr, &failure) || !errors.Is(acceptErr, workspaceresult.ErrOperationResultUnavailable) {
		t.Fatalf("closed helper after a failed proof = %v; want no result rather than an accepted failure", acceptErr)
	}
}
