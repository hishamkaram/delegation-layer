// Package infrastructure owns resident infrastructure resources.
package infrastructure

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"golang.org/x/sys/unix"
)

// Lease owns one descriptor reference to the resident instance flock. Only
// election or trusted inheritance establishes ownership; validation never locks.
// Its mutex serializes borrowed use and closure, not the resident's policy.
// Never unlink its lock file in a live root. Root disposal must first prove
// resident closure and a free instance lease, independently of this descriptor.
type Lease struct {
	mu       sync.Mutex
	file     *os.File
	identity *instancefile.Identity
}

// TryAcquireLease attempts election once. A busy lease returns (nil, false, nil).
// The caller supplies an existing, protected private parent directory and keeps
// that directory stable. This operation creates only the lock file.
func TryAcquireLease(ctx context.Context, path string) (*Lease, bool, error) {
	return tryAcquireLease(ctx, path, true)
}

// Preflight may borrow an existing instance inode, never repair a missing one.
func tryAcquireExistingLease(ctx context.Context, path string) (*Lease, bool, error) {
	return tryAcquireLease(ctx, path, false)
}

func tryAcquireLease(ctx context.Context, path string, create bool) (*Lease, bool, error) {
	if ctx == nil {
		return nil, false, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := instancefile.ValidateParent(path); err != nil {
		return nil, false, err
	}
	if !create {
		return acquireExistingLeaseFile(ctx, path)
	}
	lock, err := filelease.OpenLockFileContext(ctx, path, filelease.LockLevelNone)
	if err != nil {
		return nil, false, err
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		closeErr := lock.Close()
		if errors.Is(err, task.ErrLockBusy) && closeErr == nil {
			return nil, false, nil
		}
		return nil, false, errors.Join(err, closeErr)
	}
	file, err := lock.TakeExclusiveFile()
	if err != nil {
		return nil, false, errors.Join(err, lock.Close())
	}
	lease, err := AdoptInheritedLease(file, path)
	return lease, err == nil, err
}

func acquireExistingLeaseFile(ctx context.Context, path string) (*Lease, bool, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false, err
	}
	file := os.NewFile(uintptr(fd), path)
	lease, err := adoptLease(file, path)
	if err != nil {
		return nil, false, errors.Join(err, file.Close())
	}
	if err = ctx.Err(); err == nil {
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	}
	if err != nil {
		closeErr := lease.Close()
		if (errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN)) && closeErr == nil {
			return nil, false, nil
		}
		return nil, false, errors.Join(err, closeErr)
	}
	return lease, true, nil
}

// AdoptInheritedLease consumes file, including on failure. The fixed trusted
// child entry must establish that it inherited an already-held exclusive flock
// from its trusted birth chain. Native descriptor identity is not root or
// startup authority, and this constructor cannot prove that a flock is held.
// It never acquires a flock. CLOEXEC is set before any other validation; callers
// must invoke this before spawning children or serving requests.
func AdoptInheritedLease(file *os.File, path string) (*Lease, error) {
	if file == nil {
		return nil, os.ErrInvalid
	}
	lease, err := adoptLease(file, path)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return lease, nil
}

func adoptLease(file *os.File, path string) (*Lease, error) {
	identity, err := instancefile.Protect(file, path)
	if err != nil {
		return nil, err
	}
	return &Lease{file: file, identity: identity}, nil
}

// WithHeld performs a checked operation under the lease's closure guard without
// exposing its descriptor. Resident-authority validation and daemon Start use
// this boundary. The callback must not reenter this lease or call Close.
// This guard alone cannot establish trusted inherited ownership.
func (l *Lease) WithHeld(ctx context.Context, callback func() error) error {
	if callback == nil {
		return os.ErrInvalid
	}
	return l.WithHeldFile(ctx, func(*os.File) error { return callback() })
}

// WithHeldFile borrows the checked descriptor only for explicit child-at-birth
// inheritance. Use WithHeld for other operations to prevent descriptor leaks.
// The callback must not close, unlock, replace, or retain the descriptor and must
// not call Close on this lease. Native Start and its authority checks belong
// together inside this callback. Cancellation is checked before borrowing;
// an active callback remains responsible for its own completion.
func (l *Lease) WithHeldFile(ctx context.Context, callback func(*os.File) error) error {
	if l == nil || ctx == nil || callback == nil {
		return os.ErrInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.identity.ValidateHeld(ctx, l.file); err != nil {
		return err
	}
	return callback(l.file)
}

// Close drops only this descriptor reference, never LOCK_UN: inherited
// references must retain their flock. It waits for the active borrower.
func (l *Lease) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	return file.Close()
}
