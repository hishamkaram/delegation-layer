package scenario

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/unexpectedexpiry"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

func Run(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, environment []string) (workspace.OperationResult, error) {
	t.Helper()
	var candidate workspace.OperationResult
	var actionErr error
	workErr, stopErr := execution.RunSupervised(operation.Deadline(), execution.SupervisedOptions{Stopper: unexpectedexpiry.Stopper{}}, func(scope execution.PreflightScope) error {
		candidate, actionErr = workspaceworker.RunAction(scope, store, operation, environment)
		return nil
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("verification supervision failed: %v %v", workErr, stopErr)
	}
	return candidate, actionErr
}
