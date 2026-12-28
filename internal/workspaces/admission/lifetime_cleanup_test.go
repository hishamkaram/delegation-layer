package admission

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsdispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	"golang.org/x/sys/unix"
)

func TestPrepareDispatchRetainsPartialUseOwnerThroughFinish(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	holdOtherWorkspaceUse(t, fixture.Store, fixture.Resource.Request().WorkspaceID)
	observer, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := &partialUseOwnerFault{cause: context.DeadlineExceeded, cancel: cancel, ownerID: fixture.Resource.Request().WorkspaceID}
	fixture.Store.SetFaultInjector(fault)
	var managed *Admission
	var partial *taskdir.LifetimeOwnerCleanupError
	t.Cleanup(func() {
		fixture.Store.SetFaultInjector(nil)
		if partial != nil {
			if releaseErr := partial.Lease().Release(); releaseErr != nil {
				t.Error(releaseErr)
				return
			}
		}
		if closeErr := managed.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	request := workspaceDispatchFixtureRequest()
	request.WorkspaceID = fixture.Resource.Request().WorkspaceID
	var err error
	managed, _, err = PrepareDispatchContext(observer, request, wssubmission.OperationOptions{Environment: []string{}}, fixture.Store, operationtest.TeamDigestTaskID, fixture.Resource.Request().SourceCwd, []byte("work"))
	if managed == nil || !errors.As(err, &partial) || managed.owner != partial.Lease() {
		t.Fatalf("dispatch lost its partial native owner: %v", err)
	}
	finished := managed.FinishContext(observer, fixture.Store, err, false, nil)
	var retained *AdmissionCleanupError
	if !errors.As(finished.CloseError, &retained) || retained.Admission() != managed || !managed.CleanupPending() {
		t.Fatalf("Finish lost its cleanup-only admission: %+v", finished)
	}
	if fault.unlocks != 1 || wspending.PendingError(finished.CloseError) {
		t.Fatalf("Finish retried or classified failed unwind pending: unlocks=%d error=%v", fault.unlocks, finished.CloseError)
	}
	fixture.Store.SetFaultInjector(nil)
	if closeErr := retained.Admission().Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if managed.CleanupPending() || partial.Lease().CleanupPending() {
		t.Fatal("explicit admission cleanup left native ownership")
	}
}

func TestContinuationRetainsPartialResourceOwner(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	holdOtherWorkspaceUse(t, fixture.Store, fixture.Resource.Request().WorkspaceID)
	fault := &partialUseOwnerFault{cause: context.DeadlineExceeded, ownerID: fixture.Resource.Request().WorkspaceID}
	fixture.Store.SetFaultInjector(fault)
	var retained *AdmissionCleanupError
	t.Cleanup(func() {
		fixture.Store.SetFaultInjector(nil)
		if retained != nil {
			if closeErr := retained.Admission().Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	predecessor := taskspec.TaskRecord{Workspace: &taskworkspace.WorkspaceBinding{ID: fixture.Resource.Request().WorkspaceID}}
	view, continuationErr := PrepareContinuation(t.Context(), fixture.Store, predecessor, "", wssubmission.OperationOptions{})
	if view != nil || !errors.As(continuationErr, &retained) || wspending.PendingError(continuationErr) || fault.unlocks != 1 {
		t.Fatalf("continuation lost failed unwind: view=%+v error=%v unlocks=%d", view, continuationErr, fault.unlocks)
	}
}

func holdOtherWorkspaceUse(t *testing.T, store *taskdir.Store, workspaceID string) {
	t.Helper()
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	held := &Admission{}
	t.Cleanup(func() {
		if closeErr := held.Close(); closeErr != nil {
			t.Error(closeErr)
			return
		}
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	held.resource, err = workspaceresource.LoadResource(t.Context(), other, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	held.owner, err = held.resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
}

type partialUseOwnerFault struct {
	faultfixture.BaseFaultInjector
	cause   error
	ownerID string
	cancel  context.CancelFunc
	armed   bool
	unlocks int
}

func (*partialUseOwnerFault) OnLockFileBarrier(string) error      { return nil }
func (*partialUseOwnerFault) OnLockParentDirBarrier(string) error { return nil }
func (f *partialUseOwnerFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".lifetime-owner.lock" && filepath.Base(filepath.Dir(path)) == f.ownerID && operation&unix.LOCK_EX != 0 {
		f.armed = true
		if f.cancel != nil {
			f.cancel()
		}
	}
	if f.armed && filepath.Base(path) == ".maintenance.lock" && operation&unix.LOCK_UN != 0 {
		f.unlocks++
		return f.cause
	}
	return nil
}

func workspaceDispatchFixtureRequest() wsdispatch.DispatchRequest {
	return wsdispatch.DispatchRequest{
		Isolation: "git-worktree", Provider: "fixture:test", RunnerOwnership: taskmeta.RunnerOwnershipManaged,
		Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"},
	}
}

// HoldContendedUse installs the same private lease conflict for the checkpoint consumer.
func HoldContendedUse(t *testing.T, store *taskdir.Store, workspaceID string) func() int {
	t.Helper()
	holdOtherWorkspaceUse(t, store, workspaceID)
	fault := &partialUseOwnerFault{cause: context.DeadlineExceeded, ownerID: workspaceID}
	store.SetFaultInjector(fault)
	return func() int { return fault.unlocks }
}
