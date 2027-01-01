package supervisorstatus_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

// maintenanceLock acts on one use of the maintenance lock. Status takes that
// lock last for its listing check.
type maintenanceLock struct {
	faultfixture.BaseFaultInjector
	path     string
	uses     int
	last     int
	onLock   func()
	onUnlock error
}

func (f *maintenanceLock) OnLockFileBarrier(string) error      { return nil }
func (f *maintenanceLock) OnLockParentDirBarrier(string) error { return nil }
func (f *maintenanceLock) OnFlock(path string, operation int) error {
	if path != f.path {
		return nil
	}
	if operation == unix.LOCK_UN {
		if f.uses == f.last {
			return f.onUnlock
		}
		return nil
	}
	f.uses++
	if f.uses == f.last && f.onLock != nil {
		f.onLock()
	}
	return nil
}

type listedStatus struct {
	control *controlresponse.SupervisorControl
	code    int
	err     error
}

func observeListed(ctx context.Context, store *taskdir.Store) listedStatus {
	lookup := func() installation.ExecutableLookup { return installation.ExecutableLookup{} }
	response, code, err := supervisorstatus.Observe(ctx, store, store.Root, lookup, pueue.Options{}, supervisorview.New("status"))
	return listedStatus{response.SupervisorControl, code, err}
}

// listedRoot is an open root with its undisturbed status, and a lock that acts
// on the listing of the next one. A damaged upgrade journal, if asked for,
// fails status before its listing.
func listedRoot(t *testing.T, damaged bool) (*taskdir.Store, listedStatus, *maintenanceLock) {
	t.Helper()
	root := unscannedRoot(t, damaged, `"phase":"abandoning"`)
	if damaged {
		if err := os.WriteFile(filepath.Join(root, ".supervisor", "bootstrap.pending"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lock := &maintenanceLock{path: filepath.Join(store.Root, ".maintenance.lock")}
	store.SetFaultInjector(lock)
	undisturbed := observeListed(t.Context(), store)
	if lock.uses == 0 || (undisturbed.err != nil) != damaged {
		t.Fatalf("status used the lock %d times: %v", lock.uses, undisturbed.err)
	}
	lock.last, lock.uses = lock.uses, 0
	return store, undisturbed, lock
}

// A listing that cannot release the maintenance lock hands its lease to the
// caller. An earlier failure keeps its own words, but must not drop the lease:
// the store cannot close while it is held.
func TestStatusKeepsTheLeaseOfAListingThatCannotUnlock(t *testing.T) {
	for name, damaged := range map[string]bool{"alone": false, "beside an earlier failure": true} {
		t.Run(name, func(t *testing.T) {
			store, earlier, lock := listedRoot(t, damaged)
			lock.onUnlock = unix.EIO
			got := observeListed(t.Context(), store)
			lock.onUnlock = nil
			var owner *taskdir.ConnectorMaintenanceCleanupError
			if got.code != 1 || !errors.As(got.err, &owner) || !taskdir.CleanupRetainsStore(got.err, store) || !errors.Is(got.err, unix.EIO) {
				t.Fatalf("exit %d, lease lost after the failed unlock: %v", got.code, got.err)
			}
			if err := owner.Release(); err != nil {
				t.Fatal(err)
			}
			if damaged && (got.err.Error() != earlier.err.Error() || got.control.ReasonCode != earlier.control.ReasonCode || got.control.NextAction != earlier.control.NextAction) {
				t.Errorf("%v, %+v, want the earlier failure %v, %+v", got.err, got.control, earlier.err, earlier.control)
			}
		})
	}
}

// A listing that ran out of its caller's time found nothing, so a complete
// reply stays as it is.
func TestStatusKeepsItsReplyWhenOnlyTheListingIsInterrupted(t *testing.T) {
	store, want, lock := listedRoot(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lock.onLock = cancel
	got := observeListed(ctx, store)
	if ctx.Err() == nil {
		t.Fatal("the listing was not interrupted")
	}
	if got.code != 0 || got.err != nil || got.control.FirstBlocker != nil || got.control.NextAction != want.control.NextAction || got.control.State != want.control.State {
		t.Fatalf("exit %d, %+v, want %+v: %v", got.code, got.control, want.control, got.err)
	}
}
