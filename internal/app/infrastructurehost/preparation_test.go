package infrastructurehost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationworker"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lifetimelease"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type testStores struct{}

func (testStores) OpenNative(context.Context, string) (*taskdir.Store, error) {
	return nil, os.ErrInvalid
}

func (testStores) RetainsStore(cause error, store *taskdir.Store) bool {
	return taskdir.CleanupRetainsStore(cause, store)
}

func TestInfrastructurePreparationCleanupRetainsExactOwner(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	lease := lifetimelease.Acquire(t, store)
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := lease.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	fault := errors.New("resident admission release failed")
	store.SetFaultInjector(&lifetimelease.UnlockFault{Cause: fault})
	owner := &infrastructurePreparationOwner{store: store, stores: testStores{}}
	cleanupErr := owner.close(lease.ReleaseWithError(nil))
	var retained *infrastructurePreparationCleanupError
	if !errors.Is(cleanupErr, fault) || !errors.As(cleanupErr, &retained) || retained.owner != owner {
		t.Fatalf("resident lost its exact cleanup owner: %v", cleanupErr)
	}
	// This owner must keep the borrowed store open until its dependent lease settles.
	if errors.Is(cleanupErr, task.ErrLockBusy) {
		t.Fatal("finalization attempted Store.Close behind unresolved admission cleanup")
	}
	var marker interface{ RetainsResidentCleanup() }
	if !errors.As(cleanupErr, &marker) {
		t.Fatal("resident server cannot retain the cleanup-owning error")
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("resident closed the borrowed Store: %v", err)
	}
	store.SetFaultInjector(nil)
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestInfrastructurePreparationDeadlineRetainsCanonicalResources(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	owner := &infrastructurePreparationOwner{store: store, stores: testStores{}}
	selected := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		ControlEnvironment: []string{"CONTROL=accepted"}, MaintenanceEnvironment: []string{"MAINTENANCE=accepted"}, SupervisorExecutable: filepath.Join(store.Root, "pueue"),
	}
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), time.Minute)
	defer cancel()
	started, actionDone := make(chan struct{}), make(chan struct{})
	gate, callbackDone := make(chan struct{}), make(chan struct{})
	var release sync.Once
	var result preparationworker.Result
	lateFault := errors.New("canonical action completed with a late fault")
	t.Cleanup(func() {
		release.Do(func() { close(gate) })
		awaitPreparationFixture(t, actionDone)
		awaitPreparationFixture(t, callbackDone)
	})
	go func() {
		defer close(callbackDone)
		result = preparationworker.Run(ctx, selected, func(accepted infralaunch.LaunchContext) preparationworker.Result {
			defer close(actionDone)
			close(started)
			<-gate
			if accepted.ControlEnvironment[0] != "CONTROL=accepted" {
				return preparationworker.Result{Err: owner.close(infraorigin.ErrIdentity)}
			}
			return preparationworker.Result{Err: owner.close(lateFault)}
		})
	}()
	awaitPreparationFixture(t, started)
	ctx.Expire()
	awaitPreparationFixture(t, callbackDone)
	var retained *preparationworker.RetainedError
	if !errors.Is(result.Err, context.DeadlineExceeded) || !errors.As(result.Err, &retained) || !retained.CleanupPending() {
		t.Fatalf("expired callback did not retain its actual action: %v", result.Err)
	}
	requirePreparationStoreOpen(t, store)
	selected.ControlEnvironment[0] = "CONTROL=caller-mutated"
	release.Do(func() { close(gate) })
	awaitPreparationFixture(t, retained.CleanupDone())
	if retained.CleanupPending() || !errors.Is(retained.CleanupErr(), lateFault) || errors.Is(result.Err, lateFault) {
		t.Fatalf("completion lost custody, late fault or immutable callback policy: %v", retained.CleanupErr())
	}
	if _, err := store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("completed action did not close its owned Store: %v", err)
	}
}

func requirePreparationStoreOpen(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("callback expiry closed the owned Store: %v", err)
	}
}

func TestInfrastructurePreparationInvalidBootstrapCompletionRetainsParent(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	owner := &infrastructurePreparationOwner{store: store, stores: testStores{}}
	cause := owner.close(&pueue.BootstrapCleanupError{})
	var retained *infrastructurePreparationCleanupError
	if !errors.Is(cause, infraorigin.ErrIdentity) || !errors.As(cause, &retained) || !retained.CleanupPending() {
		t.Fatalf("invalid bootstrap completion released the owned parent: %v", cause)
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("invalid bootstrap completion closed the Store: %v", err)
	}
	if failure := (Host{}).ClassifyPreparation(cause); !failure.IndependentFault {
		t.Fatal("retained cleanup did not enter resident fail-stop classification")
	}
}

func TestInfrastructurePreparationReleaseFaultStopsAdmissionWithoutHandles(t *testing.T) {
	fault := errors.Join(task.ErrEvidenceFault, errors.New("retired handle release failure"))
	retained := newInfrastructurePreparationCleanupError(&infrastructurePreparationOwner{}, fault)
	awaitPreparationFixture(t, retained.CleanupDone())
	if retained.CleanupPending() || !errors.Is(retained.CleanupErr(), fault) {
		t.Fatal("release failure became usable-handle custody or lost diagnostics")
	}
	if failure := (Host{}).ClassifyPreparation(retained); !failure.IndependentFault {
		t.Fatal("release fault without handles did not stop resident admission")
	}
}

func awaitPreparationFixture(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("owned preparation fixture did not join")
	}
}
