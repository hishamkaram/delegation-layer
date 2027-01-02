package supervisorstatus_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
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

// listedFixture selects what the status of a root finds before its listing.
type listedFixture struct {
	withdrawal bool // an unfinished withdrawal, whose clean reply exits 0
	entry      bool // an entry that stops the listing
	damaged    bool // an unreadable upgrade record, which fails status first
}

// listedRoot is an open root with its undisturbed status, and a lock that acts
// on the listing of the next one.
func listedRoot(t *testing.T, fixture listedFixture) (*taskdir.Store, listedStatus, *maintenanceLock) {
	t.Helper()
	var retain retained
	if fixture.withdrawal || fixture.damaged {
		retain = drainAs(`"phase":"abandoning"`)
	}
	root := unscannedRoot(t, retain)
	if fixture.damaged {
		if err := os.WriteFile(filepath.Join(root, ".supervisor", "bootstrap.pending"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if fixture.entry {
		if err := os.Mkdir(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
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
	if lock.uses == 0 || (undisturbed.err != nil) != fixture.damaged {
		t.Fatalf("status used the lock %d times: %v", lock.uses, undisturbed.err)
	}
	lock.last, lock.uses = lock.uses, 0
	return store, undisturbed, lock
}

// statusThatCannotUnlock is a status whose listing fails to release its lease.
// It releases the lease that the reply carries.
func statusThatCannotUnlock(t *testing.T, store *taskdir.Store, lock *maintenanceLock) listedStatus {
	t.Helper()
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
	return got
}

// A listing that cannot release the maintenance lock hands its lease to the
// caller: the store cannot close while it is held. No next step, not even one
// that works beside an entry, makes that reply a clean one.
func TestStatusKeepsTheLeaseOfAListingThatCannotUnlock(t *testing.T) {
	for name, fixture := range map[string]listedFixture{
		"alone":                                {},
		"after an unfinished withdrawal":       {withdrawal: true},
		"after an unfinished one and an entry": {withdrawal: true, entry: true},
	} {
		t.Run(name, func(t *testing.T) {
			store, _, lock := listedRoot(t, fixture)
			if got := statusThatCannotUnlock(t, store, lock); got.control.NextAction != "stop_and_report" {
				t.Errorf("next action = %q", got.control.NextAction)
			}
		})
	}
}

// An earlier failure keeps its own words and cause beside the lease.
func TestStatusKeepsAnEarlierFailureBesideTheLease(t *testing.T) {
	store, earlier, lock := listedRoot(t, listedFixture{damaged: true})
	got := statusThatCannotUnlock(t, store, lock)
	if got.err.Error() != earlier.err.Error() || got.control.ReasonCode != earlier.control.ReasonCode || got.control.NextAction != earlier.control.NextAction {
		t.Errorf("%v, %+v, want the earlier failure %v, %+v", got.err, got.control, earlier.err, earlier.control)
	}
	if !errors.Is(earlier.err, protocol.ErrBinding) || !errors.Is(got.err, protocol.ErrBinding) {
		t.Errorf("cause of %v lost in %v", earlier.err, got.err)
	}
}

// An earlier failure keeps its identity when status also names an entry.
func TestStatusKeepsTheCauseOfAFailureBesideAnEntry(t *testing.T) {
	_, got, _ := listedRoot(t, listedFixture{damaged: true, entry: true})
	if got.code != 1 || !errors.Is(got.err, protocol.ErrBinding) || got.control.FirstBlocker == nil || got.control.FirstBlocker.Entry != "workspaces/odd" {
		t.Fatalf("exit %d, %+v: %v", got.code, got.control, got.err)
	}
}

// The next step of a failed status answers the failure, and it can work beside
// the entry: a migration replaces an unreachable supervisor without a listing.
func TestStatusKeepsTheNextStepOfAFailureBesideAnEntry(t *testing.T) {
	root := unscannedRoot(t, nil)
	if err := os.Mkdir(filepath.Join(root, ".supervisor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(supervisorroot.ConfigPath(root), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	observe := func() listedStatus {
		store, err := taskdir.OpenStore(root)
		if err != nil {
			t.Fatal(err)
		}
		observed := observeListed(t.Context(), store)
		if err = store.Close(); err != nil {
			t.Fatal(err)
		}
		return observed
	}
	failed := observe()
	if failed.code != 1 || failed.err == nil || failed.control.NextAction != "run_supervisor_migrate" {
		t.Fatalf("exit %d, %+v: %v", failed.code, failed.control, failed.err)
	}
	if err := os.Mkdir(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	named := observe()
	requireEntryBesideTheFacts(t, failed.control, named.control)
	if named.code != 1 || named.control.NextAction != failed.control.NextAction {
		t.Fatalf("exit %d, next action %q", named.code, named.control.NextAction)
	}
	if named.err == nil || !strings.HasPrefix(named.err.Error(), failed.err.Error()) || !strings.Contains(named.err.Error(), "workspaces/odd") {
		t.Fatalf("error = %v after %v", named.err, failed.err)
	}
}

// A listing that ran out of its caller's time found nothing, so a complete
// reply stays as it is.
func TestStatusKeepsItsReplyWhenOnlyTheListingIsInterrupted(t *testing.T) {
	store, want, lock := listedRoot(t, listedFixture{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lock.onLock = cancel
	got := observeListed(ctx, store)
	if ctx.Err() == nil {
		t.Fatal("the listing was not interrupted")
	}
	requireSameReply(t, want, got)
}

// Another command that holds the root hides the folders, not an entry. The
// listing does not wait for it, and the reply stays as it is.
func TestStatusKeepsItsReplyWhenAnotherCommandHoldsTheRoot(t *testing.T) {
	store, want, lock := listedRoot(t, listedFixture{entry: true, withdrawal: true})
	want.control.FirstBlocker = nil
	holder, err := os.Open(lock.path)
	if err != nil {
		t.Fatal(err)
	}
	held := errors.New("the listing did not take the lock")
	lock.onLock = func() { held = unix.Flock(int(holder.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
	got := observeListed(t.Context(), store)
	if err = errors.Join(held, holder.Close()); err != nil {
		t.Fatal(err)
	}
	requireSameReply(t, want, got)
}

func requireSameReply(t *testing.T, want, got listedStatus) {
	t.Helper()
	if got.code != 0 || got.err != nil || got.control.FirstBlocker != want.control.FirstBlocker || got.control.NextAction != want.control.NextAction || got.control.State != want.control.State {
		t.Fatalf("exit %d, %+v, want %+v: %v", got.code, got.control, want.control, got.err)
	}
}
