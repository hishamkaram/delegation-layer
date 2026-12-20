package lifetimelease

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

type UnlockFault struct {
	faultfixture.BaseFaultInjector
	Cause error
}

func (*UnlockFault) OnLockFileBarrier(string) error      { return nil }
func (*UnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *UnlockFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".lifetime-owner.lock" && operation&unix.LOCK_UN != 0 {
		return f.Cause
	}
	return nil
}

func Acquire(t *testing.T, store *taskdir.Store) *taskdir.LifetimeOwnerLease {
	t.Helper()
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err := acquire(t, store, control)
	if err != nil {
		t.Fatal(err)
	}
	return lease
}

// The open control belongs to this fixture even when acquisition fails.
// A failed acquisition can also return a lease that still needs release.
func acquire(t *testing.T, store *taskdir.Store, control *taskdir.ControlDir) (*taskdir.LifetimeOwnerLease, func() error, error) {
	t.Helper()
	lease, err := control.AcquireLifetimeOwner(t.Context())
	settle := func() error {
		store.SetFaultInjector(nil)
		if releaseErr := lease.Release(); releaseErr != nil {
			return releaseErr
		}
		return control.Close()
	}
	t.Cleanup(func() {
		if closeErr := settle(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return lease, settle, err
}

func RetainProjection(t *testing.T, store *taskdir.Store, id string) (func() error, error) {
	t.Helper()
	control, err := store.OpenInspectionContext(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	lease, settle, err := acquire(t, store, control)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("retained projection lease " + id)
	store.SetFaultInjector(&UnlockFault{Cause: fault})
	cause := lease.ReleaseWithError(nil)
	if !errors.Is(cause, fault) || !lease.CleanupPending() {
		t.Fatalf("fixture did not retain its actual lease: %v", cause)
	}
	return settle, cause
}
