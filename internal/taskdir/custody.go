package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
)

type (
	LifetimeOwnerLease struct {
		mu                  sync.Mutex
		store               *Store // Immutable original borrow; it must outlive unresolved release.
		maintenance         *filelease.LockFile
		owner               *filelease.LockFile
		ownerClosed         bool
		maintenanceUnlocked bool
		released            bool
		releaseErr          error
	}
)

// AcquireLifetimeOwner serializes the only process-scope transition owner for
// a task. It also retains the root maintenance lease so cleanup cannot remove
// the durable scope while the guardian is active. Any nonnil returned lease,
// including on error, owns cleanup and requires Release before its Store closes.
func (td *TaskDir) AcquireLifetimeOwner(ctx context.Context) (*LifetimeOwnerLease, error) {
	return td.acquireLifetimeOwnerContext(ctx, false, true)
}

// TryAcquireLifetimeOwnerContext is the nonblocking recovery probe. A busy
// result means the current guardian still owns the transition. Cancellation
// is checked before any lock or filesystem state changes.
func (td *TaskDir) TryAcquireLifetimeOwnerContext(ctx context.Context) (_ *LifetimeOwnerLease, resultErr error) {
	if ctx == nil {
		return nil, task.ErrInvalidPermit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return td.tryAcquireLifetimeOwner(ctx, true)
}

// create is true for transition/recovery owners. Observation borrows only an
// existing inode; a missing owner lock is not permission to create one.
func (td *TaskDir) tryAcquireLifetimeOwner(ctx context.Context, create bool) (*LifetimeOwnerLease, error) {
	return td.acquireLifetimeOwnerContext(ctx, true, create)
}

func (td *TaskDir) acquireLifetimeOwnerContext(ctx context.Context, nonblocking, create bool) (*LifetimeOwnerLease, error) {
	if td == nil || td.store == nil || ctx == nil {
		return nil, task.ErrInvalidPermit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lockMaintenance := td.store.maintLock.LockSH
	if nonblocking {
		lockMaintenance = td.store.maintLock.LockSHNonblockingContext
	}
	if err := lockMaintenance(ctx); err != nil {
		return nil, err
	}
	lease := newPartialLifetimeOwner(td.store)
	if err := ctx.Err(); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	dir := filepath.Join(td.Dir, lifetimepath.Directory)
	path := filepath.Join(dir, lifetimepath.OwnerLockName)
	// The owner lock is created by its first acquirer and reopened by every
	// later one, so an existing lock is reopened without a barrier and
	// without re-entering its directory. It holds no record, a flock does
	// not survive a crash, and no reader takes its presence as evidence:
	// lifetime inventories skip its name. Lifetime records are published in
	// this directory with its barrier, which also covers the lock's entry.
	owner, err := td.store.openExistingLock(path, filelease.LockLevelRun)
	if create && task.RecordAbsent(err) {
		if err = td.store.mkdirContext(ctx, dir, td.store.faultInjector); err != nil {
			return finishLifetimeOwnerAcquisition(lease, err)
		}
		owner, err = td.store.openLock(path, filelease.LockLevelRun)
	}
	if err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	lease.owner, lease.ownerClosed = owner, false
	lockOwner := owner.LockEX
	if nonblocking {
		lockOwner = owner.LockEXNonblockingContext
	}
	if err = lockOwner(ctx); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	if err = ctx.Err(); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	return lease, nil
}

func newPartialLifetimeOwner(store *Store) *LifetimeOwnerLease {
	return &LifetimeOwnerLease{store: store, maintenance: store.maintLock, ownerClosed: true}
}

// LifetimeOwnerCleanupError retains the exact lease whose cleanup is unresolved.
// It grants no transition permission. The original borrowed Store must remain
// open until Lease().Release succeeds; native Close errors may remain sticky.
type LifetimeOwnerCleanupError struct {
	lease *LifetimeOwnerLease
	cause error
}

func (e *LifetimeOwnerCleanupError) Error() string {
	if e == nil || e.cause == nil {
		return "lifetime owner acquisition cleanup unresolved"
	}
	return "lifetime owner acquisition cleanup unresolved: " + e.cause.Error()
}

func (e *LifetimeOwnerCleanupError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (e *LifetimeOwnerCleanupError) Lease() *LifetimeOwnerLease {
	if e == nil {
		return nil
	}
	return e.lease
}

func finishLifetimeOwnerAcquisition(lease *LifetimeOwnerLease, cause error) (*LifetimeOwnerLease, error) {
	result := lease.ReleaseWithError(cause)
	if lease.CleanupPending() {
		return lease, result
	}
	return nil, result
}

// ReleaseWithError preserves the work failure and retains this exact cleanup
// owner on release failure. Its original borrowed Store must outlive cleanup.
// An already-pending typed failure for this lease is not retried implicitly.
func (l *LifetimeOwnerLease) ReleaseWithError(cause error) error {
	if l.CleanupPending() && prooferr.AnyErrorNode(cause, func(node error) bool {
		var prior *LifetimeOwnerCleanupError
		return errors.As(node, &prior) && prior.Lease() == l
	}) {
		return cause
	}
	if releaseErr := l.Release(); releaseErr != nil {
		return &LifetimeOwnerCleanupError{lease: l, cause: errors.Join(cause, releaseErr)}
	}
	return cause
}

// RetainsStore is an ownership view, never acquisition or transition authority.
// Only the original borrowed Store is retained while native cleanup is unproved.
func (l *LifetimeOwnerLease) RetainsStore(store *Store) bool {
	if l == nil || store == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.store == store && (!l.ownerClosed || !l.maintenanceUnlocked)
}

// CleanupPending reports unresolved native resources, never transition authority.
func (l *LifetimeOwnerLease) CleanupPending() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.ownerClosed || !l.maintenanceUnlocked
}

func (l *LifetimeOwnerLease) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return l.releaseErr
	}
	var ownerErr error
	if !l.ownerClosed {
		ownerErr = l.owner.Close()
		if ownerErr == nil {
			l.ownerClosed = true
		}
	}

	var maintenanceErr error
	if !l.maintenanceUnlocked {
		maintenanceErr = l.maintenance.Unlock()
		l.maintenanceUnlocked = maintenanceErr == nil
	}

	l.releaseErr = errors.Join(ownerErr, maintenanceErr)
	l.released = l.ownerClosed && l.maintenanceUnlocked && l.releaseErr == nil
	return l.releaseErr
}

// DuplicateControlLeaseFiles gives the one-shot supervisor control owner
// inherited copies of the maintenance and lifetime-owner locks. The caller
// retains normal release ownership and waits for the control owner to finish;
// the owner-held copies protect the same transition if the caller exits first.
func (l *LifetimeOwnerLease) DuplicateControlLeaseFiles() ([]*os.File, error) {
	if l == nil {
		return nil, task.ErrInvalidPermit
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.releaseErr != nil || l.released || l.ownerClosed || l.maintenanceUnlocked {
		return nil, task.ErrPermitAlreadyUsed
	}
	maintenance, err := l.maintenance.DuplicateHeldFile("delegate-task-maintenance-lease")
	if err != nil {
		return nil, err
	}
	owner, err := l.owner.DuplicateHeldFile("delegate-task-lifetime-owner")
	if err != nil {
		return nil, errors.Join(err, maintenance.Close())
	}
	return []*os.File{maintenance, owner}, nil
}

func lifetimeOwnerCleanupFault(err error) bool {
	var cleanup *LifetimeOwnerCleanupError
	return errors.As(err, &cleanup)
}

const controlLifetimeOwnerLockName = ".lifetime-owner.lock"

// AcquireLifetimeOwner serializes the only process-scope transition owner for
// a control directory. The maintenance lease remains held by the returned
// LifetimeOwnerLease until Release, so cleanup cannot remove the journal while
// its guardian is active. Close waits for an acquisition already in progress;
// the returned lease remains independently releasable after Close. Any nonnil
// lease returned with an error must be retained and released before Store.Close.
func (d *ControlDir) AcquireLifetimeOwner(ctx context.Context) (_ *LifetimeOwnerLease, resultErr error) {
	return d.acquireLifetimeOwner(ctx, false)
}

// TryAcquireLifetimeOwnerContext is the observation/recovery edge. A live
// owner is left untouched; no deadline is spent waiting for that owner.
func (d *ControlDir) TryAcquireLifetimeOwnerContext(ctx context.Context) (*LifetimeOwnerLease, error) {
	return d.acquireLifetimeOwner(ctx, true)
}

func (d *ControlDir) acquireLifetimeOwner(ctx context.Context, nonblocking bool) (_ *LifetimeOwnerLease, resultErr error) {
	if d == nil || d.store == nil || ctx == nil {
		return nil, task.ErrInvalidPermit
	}
	if err := d.begin(); err != nil {
		return nil, err
	}
	defer d.end()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	lockMaintenance := d.store.maintLock.LockSH
	if nonblocking {
		lockMaintenance = d.store.maintLock.LockSHNonblockingContext
	}
	if err := lockMaintenance(ctx); err != nil {
		return nil, err
	}
	lease := newPartialLifetimeOwner(d.store)
	if err := ctx.Err(); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}

	// The owner lock is created by its first acquirer and reopened by every
	// later one, so an existing lock is reopened without a barrier. The lock
	// holds no record and a flock does not survive a crash. Readers that
	// treat its presence as evidence (an auxiliary closure and an inspection
	// maintenance disposition) do so only beside lifetime records, and those
	// are published in this directory with its barrier, which also covers
	// the lock's entry. An unbarriered lock lost before any such record is
	// the same whole absence as before its creation.
	owner, err := d.store.openLazyLock(filepath.Join(d.dir, controlLifetimeOwnerLockName), filelease.LockLevelRun)
	if err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	lease.owner, lease.ownerClosed = owner, false
	lockOwner := owner.LockEX
	if nonblocking {
		lockOwner = owner.LockEXNonblockingContext
	}
	if err = lockOwner(ctx); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}
	if err = ctx.Err(); err != nil {
		return finishLifetimeOwnerAcquisition(lease, err)
	}

	return lease, nil
}

// TryAcquireExistingLifetimeOwnerContext observes only an existing owner inode.
// It never creates directories or locks. With nil error, present=false means
// whole absence, and present=true returns the acquired lease. On error, false
// is not absence; true means the existing inode was opened (including busy).
// Any nonnil error handle remains cleanup-owned and requires Release. ControlDir
// and its borrowed Store must outlive that release. Free/absent is not closure
// evidence or native Start/Stop permission; callers own that policy.
func (d *ControlDir) TryAcquireExistingLifetimeOwnerContext(ctx context.Context) (*LifetimeOwnerLease, bool, error) {
	if d == nil || d.store == nil || ctx == nil {
		return nil, false, task.ErrInvalidPermit
	}
	if err := d.begin(); err != nil {
		return nil, false, err
	}
	defer d.end()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := d.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, false, err
	}
	lease := newPartialLifetimeOwner(d.store)
	if err := ctx.Err(); err != nil {
		return finishExistingControlOwner(lease, false, err)
	}
	owner, err := d.store.openExistingLock(filepath.Join(d.dir, controlLifetimeOwnerLockName), filelease.LockLevelRun)
	if err != nil {
		return finishExistingControlOwner(lease, false, err)
	}
	lease.owner, lease.ownerClosed = owner, false
	if err = owner.LockEXNonblockingContext(ctx); err != nil {
		return finishExistingControlOwner(lease, true, err)
	}
	if err = ctx.Err(); err != nil {
		return finishExistingControlOwner(lease, true, err)
	}
	return lease, true, nil
}

func finishExistingControlOwner(lease *LifetimeOwnerLease, present bool, cause error) (*LifetimeOwnerLease, bool, error) {
	remaining, joined := finishLifetimeOwnerAcquisition(lease, cause)
	if remaining != nil {
		return remaining, present, joined
	}
	if task.RecordAbsent(joined) {
		return nil, false, nil
	}
	return nil, present, joined
}
