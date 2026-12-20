package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"golang.org/x/sys/unix"
)

// Reopening an existing lock only reads it: it issues no barrier, so it
// cannot fail on one, and an absent lock is never created.
func TestExistingLockOpenIssuesNoBarrierAndNeverCreates(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	path := filepath.Join(s.Root, "existing-open.lock")
	created, err := s.openLock(path, filelease.LockLevelNone)
	testassert.Must(t, err)
	testassert.Must(t, created.Close())
	probe := prooffixture.FailAll()
	s.SetFaultInjector(probe)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	reopened, err := s.openExistingLock(path, filelease.LockLevelNone)
	if err != nil || len(probe.Events()) != 0 {
		t.Fatalf("existing lock open = %v with barriers %v; want none", err, probe.Events())
	}
	testassert.Must(t, reopened.Close())

	absent := filepath.Join(s.Root, "absent-open.lock")
	lock, err := s.openExistingLock(absent, filelease.LockLevelNone)
	if lock != nil || !errors.Is(err, os.ErrNotExist) || len(probe.Events()) != 0 {
		t.Fatalf("absent lock open = %v, %v with barriers %v; want absence and none", lock, err, probe.Events())
	}
	if _, statErr := os.Lstat(absent); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("an existing-only open created the lock: %v", statErr)
	}
}

// A creator may stop after linking its lock and before its barriers. The
// next creating open finds that inode and owes its initialization: it issues
// both barriers, grants nothing while one fails, and recovers on retry.
func TestCreatingLockOpenInitializesAnInterruptedCreatorsLock(t *testing.T) {
	for _, interrupted := range []string{"lock-file", "lock-parent"} {
		t.Run(interrupted, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			path := filepath.Join(s.Root, "interrupted-create.lock")
			probe := prooffixture.Report(interrupted)
			s.SetFaultInjector(probe)
			t.Cleanup(func() { s.SetFaultInjector(nil) })
			lock, err := s.openLock(path, filelease.LockLevelNone)
			if lock != nil || !errors.Is(err, prooffixture.ErrReportBarrier) {
				t.Fatalf("interrupted creation = %v, %v; want the barrier failure", lock, err)
			}
			if _, statErr := os.Lstat(path); statErr != nil {
				t.Fatalf("interrupted creation left no lock inode: %v", statErr)
			}

			probe.Clear()
			lock, err = s.openLock(path, filelease.LockLevelNone)
			if lock != nil || !errors.Is(err, prooffixture.ErrReportBarrier) {
				t.Fatalf("winner open with a failed barrier = %v, %v; want the barrier failure", lock, err)
			}
			probe.Recover()
			lock, err = s.openLock(path, filelease.LockLevelNone)
			testassert.Must(t, err)
			testassert.Must(t, lock.Close())
			if want := []string{"lock-file:" + path, "lock-parent:" + path}; !slices.Equal(probe.Events(), want) {
				t.Fatalf("winner open issued %v, want %v", probe.Events(), want)
			}
		})
	}
}

// The control lifetime owner lock is created by its first acquirer. A later
// acquisition reopens it and issues no barrier, also after a creator that
// stopped before its own; only the creating acquisition can fail on one.
func TestControlLifetimeOwnerReacquisitionIssuesNoBarrier(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	probe := prooffixture.FailAll()
	s.SetFaultInjector(probe)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	lease, err := d.AcquireLifetimeOwner(t.Context())
	if lease != nil || !errors.Is(err, prooffixture.ErrReportBarrier) {
		t.Fatalf("creating acquisition with a failed barrier = %v, %v; want the barrier failure", lease, err)
	}
	owner := filepath.Join(d.dir, controlLifetimeOwnerLockName)
	if want := []string{"lock-file:" + owner}; !slices.Equal(probe.Events(), want) {
		t.Fatalf("creating acquisition issued %v, want %v", probe.Events(), want)
	}

	for range 2 {
		probe.Clear()
		lease, err = ownerlease.Acquire(t.Context(), t, d.AcquireLifetimeOwner)
		if err != nil || len(probe.Events()) != 0 {
			t.Fatalf("reacquisition = %v with barriers %v; want the lease and none", err, probe.Events())
		}
		testassert.Must(t, lease.Release())
	}
}

// The task lifetime owner lock follows the same rule: its creating
// acquisition can fail on a barrier, and a reacquisition issues none.
func TestTaskLifetimeOwnerReacquisitionIssuesNoBarrier(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	first, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, first.Release())
	probe := prooffixture.FailAll()
	s.SetFaultInjector(probe)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	lease, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil || len(probe.Events()) != 0 {
		t.Fatalf("reacquisition = %v with barriers %v; want the lease and none", err, probe.Events())
	}
	testassert.Must(t, lease.Release())
}

const maintenanceLockBase = ".maintenance.lock"

func TestLastSharedUnlockFailureRetainsOwnershipUntilRetry(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	other := independentStore(t, store)
	injected := errors.New("injected last shared unlock failure")
	fault := ownMaintenanceUnlockFault(t, store, injected)

	testassert.Must(t, store.maintLock.LockSHNonblocking())
	if err := store.maintLock.Unlock(); !errors.Is(err, injected) {
		t.Fatalf("last shared unlock error = %v, want injected failure", err)
	}
	requireMaintenanceExclusiveBusy(t, other, "after failed last shared unlock")

	testassert.Must(t, store.maintLock.Unlock())
	if got := fault.unlockCalls(maintenanceLockBase); got != 2 {
		t.Fatalf("native unlock calls after retry = %d, want 2", got)
	}
	requireMaintenanceExclusiveFree(t, other)
}

func TestSharedUnlockReleasesKernelLeaseOnlyWithLastReference(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	other := independentStore(t, store)
	injected := errors.New("injected final shared unlock failure")
	fault := ownMaintenanceUnlockFault(t, store, injected)

	testassert.Must(t, store.maintLock.LockSHNonblocking())
	testassert.Must(t, store.maintLock.LockSHNonblocking())
	testassert.Must(t, store.maintLock.Unlock())
	if got := fault.unlockCalls(maintenanceLockBase); got != 0 {
		t.Fatalf("native unlock calls with a remaining shared reference = %d, want 0", got)
	}
	requireMaintenanceExclusiveBusy(t, other, "with a remaining shared reference")

	if err := store.maintLock.Unlock(); !errors.Is(err, injected) {
		t.Fatalf("final shared unlock error = %v, want injected failure", err)
	}
	if got := fault.unlockCalls(maintenanceLockBase); got != 1 {
		t.Fatalf("native unlock calls after failed final unlock = %d, want 1", got)
	}
	requireMaintenanceExclusiveBusy(t, other, "after failed final shared unlock")

	testassert.Must(t, store.maintLock.Unlock())
	if got := fault.unlockCalls(maintenanceLockBase); got != 2 {
		t.Fatalf("native unlock calls after final retry = %d, want 2", got)
	}
	requireMaintenanceExclusiveFree(t, other)
}

func TestCloseReleasesSharedLeaseRetainedByFailedUnlock(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	other := independentStore(t, store)
	injected := errors.New("injected shared unlock failure before close")
	fault := ownMaintenanceUnlockFault(t, store, injected)

	testassert.Must(t, store.maintLock.LockSHNonblocking())
	if err := store.maintLock.Unlock(); !errors.Is(err, injected) {
		t.Fatalf("shared unlock error = %v, want injected failure", err)
	}
	requireMaintenanceExclusiveBusy(t, other, "after failed shared unlock")

	testassert.Must(t, store.maintLock.Close())
	if got := fault.unlockCalls(maintenanceLockBase); got != 2 {
		t.Fatalf("native unlock calls after close = %d, want 2", got)
	}
	if err := store.maintLock.LockSHNonblocking(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shared lock after close error = %v, want closed descriptor", err)
	}
	requireMaintenanceExclusiveFree(t, other)
}

func TestExclusiveUnlockFailureRetainsOwnershipUntilRetry(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	other := independentStore(t, store)
	injected := errors.New("injected exclusive unlock failure")
	fault := ownMaintenanceUnlockFault(t, store, injected)

	testassert.Must(t, store.maintLock.LockEXNonblocking())
	if err := store.maintLock.Unlock(); !errors.Is(err, injected) {
		t.Fatalf("exclusive unlock error = %v, want injected failure", err)
	}
	requireMaintenanceExclusiveBusy(t, other, "after failed exclusive unlock")

	testassert.Must(t, store.maintLock.Unlock())
	if got := fault.unlockCalls(maintenanceLockBase); got != 2 {
		t.Fatalf("native unlock calls after exclusive retry = %d, want 2", got)
	}
	requireMaintenanceExclusiveFree(t, other)
}

func TestProbeMaintenanceUnlockFailureKeepsStoreOwned(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	other := independentStore(t, store)
	injected := errors.New("injected probe maintenance unlock failure")
	fault := &lifetimeOwnerReleaseFault{failPath: maintenanceLockBase, failures: []error{injected}}
	store.SetFaultInjector(fault)
	t.Cleanup(func() {
		// Release the one reference the failed probe retained, if the body
		// stopped before its own retry, so the shared store cleanup can close.
		store.SetFaultInjector(nil)
		testassert.Must(t, store.maintLock.Unlock())
	})

	if err := store.ProbeFilesystemSupport(); !errors.Is(err, injected) {
		t.Fatalf("probe error = %v, want injected maintenance unlock failure", err)
	}
	if err := store.Close(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("store close after failed probe unlock = %v, want lock busy", err)
	}
	requireMaintenanceExclusiveBusy(t, other, "after failed probe maintenance unlock")

	store.SetFaultInjector(nil)
	testassert.Must(t, store.maintLock.Unlock())
	if got := fault.unlockCalls(maintenanceLockBase); got != 1 {
		t.Fatalf("injected unlock calls = %d, want 1 before the fault was cleared", got)
	}
	requireMaintenanceExclusiveFree(t, other)
	testassert.Must(t, store.Close())
}

// ownMaintenanceUnlockFault installs one injected maintenance unlock failure
// for a test that owns every maintenance reference on store. Cleanup clears the
// fault and closes that owned LockFile, releasing any reference a failed body
// left behind, before the shared store cleanup runs.
func ownMaintenanceUnlockFault(t *testing.T, store *Store, failure error) *lifetimeOwnerReleaseFault {
	t.Helper()
	fault := &lifetimeOwnerReleaseFault{failPath: maintenanceLockBase, failures: []error{failure}}
	store.SetFaultInjector(fault)
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		testassert.Must(t, store.maintLock.Close())
	})
	return fault
}

func independentStore(t *testing.T, store *Store) *Store {
	t.Helper()
	other, err := OpenStore(store.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	return other
}

func requireMaintenanceExclusiveBusy(t *testing.T, other *Store, state string) {
	t.Helper()
	err := other.maintLock.LockEXNonblocking()
	if err == nil {
		releaseErr := other.maintLock.Unlock()
		t.Fatalf("independent exclusive maintenance lock %s acquired, want lock busy (release: %v)", state, releaseErr)
	}
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("independent exclusive maintenance lock %s = %v, want lock busy", state, err)
	}
}

func requireMaintenanceExclusiveFree(t *testing.T, other *Store) {
	t.Helper()
	testassert.Must(t, other.maintLock.LockEXNonblocking())
	testassert.Must(t, other.maintLock.Unlock())
}

func TestMissingStableLockIsNeverRecreated(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	req, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, ".run.lock")
	testassert.Must(t, os.Remove(path))
	opened, err := s.OpenTask(td.TaskID)
	if err == nil || opened != nil {
		t.Fatal("OpenTask recreated missing run lock")
	}
	testfiles.RequireAbsent(t, path)
	opened, err = s.CreateTask(td.TaskID, req, []byte("hello brief"), meta)
	if err == nil || opened != nil {
		t.Fatal("CreateTask recreated guarded stable lock")
	}
	testfiles.RequireAbsent(t, path)
}

type lockFault struct {
	faultfixture.BaseFaultInjector
	path       string
	failFile   bool
	failParent bool
	failures   []error
	calls      int
}

func (f *lockFault) OnLockFileBarrier(path string) error {
	if f.failFile && filepath.Base(path) == f.path {
		return errors.New("lock file barrier")
	}
	return nil
}

func (f *lockFault) OnLockParentDirBarrier(path string) error {
	if f.failParent && filepath.Base(path) == f.path {
		return errors.New("lock parent barrier")
	}
	return nil
}

func (f *lockFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) != f.path || operation == unix.LOCK_UN {
		return nil
	}
	f.calls++
	if len(f.failures) > 0 {
		e := f.failures[0]
		f.failures = f.failures[1:]
		return e
	}
	return nil
}

func TestLockFailuresAndRetry(t *testing.T) {
	for _, kind := range []string{"file", "parent"} {
		t.Run(kind, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			req, meta, brief := taskfixture.Input(t, s.RootID)
			s.SetFaultInjector(&lockFault{path: ".admission.lock", failFile: kind == "file", failParent: kind == "parent"})
			td, err := s.CreateTask(req.TaskID, req, brief, meta)
			if td != nil || err == nil {
				t.Fatal("lock initialization failure granted preparation")
			}
			testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", req.TaskID, "task.json"))
		})
	}
	t.Run("EINTR-busy-and-error", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		hook := &lockFault{path: ".run.lock", failures: []error{unix.EINTR}}
		s.SetFaultInjector(hook)
		testassert.Must(t, td.runLock.LockEXNonblocking())
		if hook.calls != 2 {
			t.Fatalf("EINTR calls %d", hook.calls)
		}
		testassert.Must(t, td.runLock.Unlock())
		hook.failures = []error{unix.EWOULDBLOCK}
		if err := td.runLock.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
			t.Fatal(err)
		}
		hook.failures = []error{unix.EBADF}
		if err := td.runLock.LockEXNonblocking(); !errors.Is(err, unix.EBADF) {
			t.Fatal(err)
		}
		testassert.Must(t, td.runLock.LockEXNonblocking())
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		if err := td.runLock.LockEX(ctx); !errors.Is(err, task.ErrLockBusy) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		testassert.Must(t, td.runLock.Unlock())
	})
}

type proofUnlockFailure struct {
	lockFault
	unlocks int
}

func (f *proofUnlockFailure) OnFlock(path string, operation int) error {
	if filepath.Base(path) == f.path && operation == unix.LOCK_UN {
		f.unlocks++
		return unix.EIO
	}
	return nil
}
