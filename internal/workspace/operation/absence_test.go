package operation_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"

	"github.com/hishamkaram/delegation-layer/internal/task"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

func TestWorkspaceMissingResultDoesNotHideTransactionFailure(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	injected := errors.New("result transaction unlock failed")
	fault := &lockfault.Unlock{Path: filepath.Join(store.Root, "workspace-operations", operation.Request().OperationID, ".operation.lock"), Failure: injected}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	_, err := operation.Result(t.Context())
	if !fault.Fired || !errors.Is(err, injected) || task.RecordAbsent(err) {
		t.Fatalf("transaction failure was classified as result absence: %v", err)
	}
}
