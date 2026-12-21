package usecleanup

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/manageduse"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"golang.org/x/sys/unix"
)

type Wake func(context.Context, *taskdir.Store, *taskdir.TaskDir) error

// The guardian owns its recovery budget independently of a caller.
type Guardian func(*taskdir.Store, *taskdir.TaskDir) error

func JoinedBusy(t *testing.T, wake Wake, guardian Guardian) {
	fault := errors.New("injected failed use-owner maintenance release")
	for _, test := range []struct {
		name, kind string
		fault      error
	}{{"wake", "wake", fault}, {"guardian", "guardian", fault}, {"wake-deadline", "wake", context.DeadlineExceeded}, {"guardian-deadline", "guardian", context.DeadlineExceeded}} {
		t.Run(test.name, func(t *testing.T) { testWorkspaceBusyCleanup(t, test.kind, test.fault, wake, guardian) })
	}
}

func testWorkspaceBusyCleanup(t *testing.T, kind string, fault error, wake Wake, guardian Guardian) {
	t.Helper()
	store, resource, use := manageduse.New(t)
	holdWorkspaceOtherUseOwner(t, store, resource.Request().WorkspaceID)
	injector := &workspaceBusyReleaseFault{cause: fault}
	store.SetFaultInjector(injector)
	var retained *workspaceuse.CleanupError
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if retained != nil {
			if cleanupErr := retained.Cleanup(); cleanupErr != nil {
				t.Error(cleanupErr)
			}
		}
	})
	var resultErr error
	if kind == "wake" {
		resultErr = wake(t.Context(), store, use.Task)
	} else {
		resultErr = guardian(store, use.Task)
	}
	if !errors.As(resultErr, &retained) || retained.RetainedStore() != store {
		t.Fatalf("failed unwind lost its exact resource/Store cleanup owner: %v", resultErr)
	}
	partial := requireWorkspaceLifetimeFault(t, store, resultErr, fault, injector.unlocks)
	store.SetFaultInjector(nil)
	if cleanupErr := retained.Cleanup(); cleanupErr != nil {
		t.Fatal(cleanupErr)
	}
	if partial.Lease().CleanupPending() || retained.RetainedStore() != nil {
		t.Fatal("explicit child-first cleanup left owned native handles")
	}
	if workspacepending.PendingError(errors.Join(workspace.ErrPending, resultErr)) || workspaceuse.Retryable(resultErr) {
		t.Fatal("resolved historical cleanup fault became pending")
	}
}

func requireWorkspaceLifetimeFault(t *testing.T, store *taskdir.Store, resultErr, fault error, unlocks int) *taskdir.LifetimeOwnerCleanupError {
	t.Helper()
	if !errors.Is(resultErr, task.ErrLockBusy) || !errors.Is(resultErr, fault) || workspacepending.PendingError(resultErr) || workspaceuse.Retryable(resultErr) {
		t.Fatalf("fault joined with native owner contention was hidden: %v", resultErr)
	}
	if workspacepending.PendingError(errors.Join(workspace.ErrPending, resultErr)) {
		t.Fatalf("pending marker hid a typed cleanup fault: %v", resultErr)
	}
	if unlocks != 1 {
		t.Fatalf("failed unwind retried implicitly: %d unlocks", unlocks)
	}
	var partial *taskdir.LifetimeOwnerCleanupError
	if !errors.As(resultErr, &partial) || !partial.Lease().RetainsStore(store) {
		t.Fatalf("lost the exact partial lifetime owner: %v", resultErr)
	}
	if _, pinErr := store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("borrowed Store closed behind partial owner: %v", pinErr)
	}
	return partial
}

func holdWorkspaceOtherUseOwner(t *testing.T, store *taskdir.Store, workspaceID string) {
	t.Helper()
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	var resource *workspaceresource.Resource
	var owner *taskdir.LifetimeOwnerLease
	t.Cleanup(func() {
		if owner != nil {
			if closeErr := owner.ReleaseWithError(nil); closeErr != nil {
				t.Error(closeErr)
				return
			}
		}
		if resource != nil {
			if closeErr := resource.Close(); closeErr != nil {
				t.Error(closeErr)
				return
			}
		}
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	resource, err = workspaceresource.LoadResource(t.Context(), other, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	owner, err = resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
}

type workspaceBusyReleaseFault struct {
	faultfixture.BaseFaultInjector
	cause   error
	armed   bool
	unlocks int
}

func (*workspaceBusyReleaseFault) OnLockFileBarrier(string) error      { return nil }
func (*workspaceBusyReleaseFault) OnLockParentDirBarrier(string) error { return nil }
func (f *workspaceBusyReleaseFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".lifetime-owner.lock" && operation&unix.LOCK_EX != 0 {
		f.armed = true
	}
	if f.armed && filepath.Base(path) == ".maintenance.lock" && operation&unix.LOCK_UN != 0 {
		f.unlocks++
		return f.cause
	}
	return nil
}
