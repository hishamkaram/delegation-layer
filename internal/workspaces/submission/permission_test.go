package submission

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"golang.org/x/sys/unix"
)

func TestWorkspaceEnqueuePermissionRejectsClosedReceiptReplay(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	if receiptErr := operation.RecordReceipt(t.Context(), 9); receiptErr != nil {
		t.Fatal(receiptErr)
	}
	operationlife.SeedRealOperationClosure(t, store, operation, wsclosure.ReadOperationProof)
	if receiptErr := operation.RecordReceipt(t.Context(), 9); receiptErr != nil {
		t.Fatalf("closed receipt replay = %v", receiptErr)
	}
	if permissionErr := operation.CheckLaunchPermission(t.Context()); !errors.Is(permissionErr, task.ErrTerminalTask) {
		t.Fatalf("closed canonical launch permission = %v", permissionErr)
	}
	if permissionErr := workspaceOperationLaunchPermission(t.Context(), operation); !errors.Is(permissionErr, workspace.ErrPending) || !wspending.PendingError(permissionErr) {
		t.Fatalf("closed receipt granted enqueue permission: %v", permissionErr)
	}
	unlockFault := errors.New("injected operation journal unlock failure")
	store.SetFaultInjector(&permissionUnlockFault{cause: unlockFault})
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	err := workspaceOperationLaunchPermission(t.Context(), operation)
	if !errors.Is(err, unlockFault) || !errors.Is(err, task.ErrTerminalTask) || wspending.PendingError(err) {
		t.Fatalf("current permission hid its storage fault: %v", err)
	}
	store.SetFaultInjector(nil)
	if closeErr := operation.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

type permissionUnlockFault struct {
	faultfixture.BaseFaultInjector
	cause error
}

func (permissionUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (permissionUnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f permissionUnlockFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".operation.lock" && operation&unix.LOCK_UN != 0 {
		return f.cause
	}
	return nil
}
