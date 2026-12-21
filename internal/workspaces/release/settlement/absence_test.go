package settlement_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"

	"github.com/hishamkaram/delegation-layer/internal/task"
	workspacesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
	"golang.org/x/sys/unix"
)

func TestWorkspaceReconcileRemovalAllowsCleanMissingRelease(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	if err := workspacesettlement.ReconcileRemoval(t.Context(), store, resource, workspacesubmission.OperationOptions{}, false); err != nil {
		t.Fatalf("missing release record was not treated as absent: %v", err)
	}
}

func TestWorkspaceReconcileRemovalRetainsUnlockFaultWithMissingRelease(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	injected := fmt.Errorf("resource release unlock: %w", unix.EIO)
	fault := &lockfault.Unlock{Path: filepath.Join(store.Root, "workspaces", resource.Request().WorkspaceID, ".operation.lock"), Failure: injected}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := workspacesettlement.ReconcileRemoval(t.Context(), store, resource, workspacesubmission.OperationOptions{}, false)
	if !fault.Fired {
		t.Fatal("resource operation unlock fault did not fire")
	}
	if !errors.Is(err, injected) || !errors.Is(err, unix.EIO) || task.RecordAbsent(err) {
		t.Fatalf("resource unlock failure was classified as release absence: %v", err)
	}
}
