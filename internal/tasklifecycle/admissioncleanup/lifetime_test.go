package admissioncleanup_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
)

func TestStoreWaitsForLifetimeCleanup(t *testing.T) {
	fixture := newOrdinaryAdmissionFixture(t)
	control, err := fixture.store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	owner, err := ownerlease.Acquire(t.Context(), t, control.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	fault := &admissionReleaseFault{name: ".lifetime-owner.lock", cause: task.ErrLockBusy}
	fault.enabled.Store(true)
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() {
		fault.enabled.Store(false)
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	cause := owner.ReleaseWithError(task.ErrLockBusy)
	var cleanup *taskdir.LifetimeOwnerCleanupError
	if !errors.As(cause, &cleanup) || cleanup.Lease() != owner {
		t.Fatalf("missing cleanup owner: %v", cause)
	}
	store, closeErr := admissioncleanup.CloseStore(fixture.store, cause)
	if store != fixture.store || closeErr != nil {
		t.Fatalf("Store closed before child: %v", closeErr)
	}
	assertLifetimeCleanupIsConcrete(t, cause)
	fault.enabled.Store(false)
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	if admissioncleanup.Pending(cause) {
		t.Fatal("settled child still blocks parent")
	}
	assertLifetimeCleanupIsConcrete(t, cause)
}

func assertLifetimeCleanupIsConcrete(t *testing.T, cause error) {
	t.Helper()
	if collectionwait.PendingOnly(cause) || supervisorwait.UncertainOnly(cause) {
		t.Fatal("cleanup became pending-only")
	}
	if !errors.Is(supervisorwait.Resolve(t.Context(), cause), task.ErrLockBusy) {
		t.Fatal("collection dropped cleanup error")
	}
}
