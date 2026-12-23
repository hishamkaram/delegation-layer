// Package filelease owns advisory kernel locks and their descriptor lifetimes.
package filelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/ancestorcreation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"golang.org/x/sys/unix"
)

var (
	ErrLockOrderViolation = errors.New("lock order violation: lock acquisition must follow maintenance -> session -> admission OR run")
	ErrLockNotHeld        = errors.New("lock is not held")
)

// LockLevel specifies hierarchy for lock acquisition.
type LockLevel int

const (
	LockLevelNone        LockLevel = 0
	LockLevelMaintenance LockLevel = 1
	LockLevelSession     LockLevel = 2
	LockLevelAdmission   LockLevel = 3
	LockLevelRun         LockLevel = 4
)

// LockFile represents a stable advisory flock lease on a file or directory inode.
// It manages reference-counted shared leases and exclusive locks to prevent
// one completed operation on a shared Store from releasing flock protection for another.
type LockFile struct {
	path        string
	level       LockLevel
	file        *os.File
	fd          int
	inode       uint64
	dev         uint64
	mu          sync.Mutex
	shCount     int
	isEx        bool
	closed      bool
	opening     bool
	faultSource func() LockFaultInjector
}

type lockMode uint8

const (
	lockModeShared lockMode = iota
	lockModeExclusive
)

type lockAttempt uint8

const (
	lockAttemptAcquired lockAttempt = iota
	lockAttemptBusy
	lockAttemptRetry
)

type lockWait struct {
	ctx         context.Context
	nonblocking bool
}

// OpenLockFile opens or creates a lock file with O_CLOEXEC, mode 0600,
// syncs the lock file AND its parent directory, and verifies FD_CLOEXEC.
// It may create the lock, so it always issues both barriers.
func OpenLockFile(path string, level LockLevel) (*LockFile, error) {
	return OpenLockFileContext(context.Background(), path, level)
}

// OpenLockFileContext is OpenLockFile bounded by ctx. ctx is checked while the
// parent directories are prepared and again immediately before the lock inode
// is opened; a parent error takes priority. Once opening starts, validation,
// barriers, and descriptor cleanup finish regardless of ctx, and no system
// call is interrupted.
func OpenLockFileContext(ctx context.Context, path string, level LockLevel) (*LockFile, error) {
	dir := filepath.Dir(path)
	if err := ancestorcreation.Create(ctx, dir, nil); err != nil {
		return nil, fmt.Errorf("creating lock parent directory %s: %w", dir, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("opening lock file %s: %w", path, err)
	}

	f, err := openLockInode(func(flags int) (*os.File, error) {
		fd, openErr := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
		if openErr != nil {
			return nil, openErr
		}
		return os.NewFile(uintptr(fd), path), nil
	}, true)
	if err != nil {
		return nil, err
	}
	lock, err := validateLockOpen(f, path, level)
	if err != nil {
		return nil, err
	}
	if err = initializeLock(lock, func() error { return diskbarrier.Directory(dir) }, nil); err != nil {
		return nil, err
	}
	return lock, nil
}

// OpenDirectoryLock opens an existing shared-resource inode. Unlike a private
// state lock, it neither changes directory permissions nor creates or syncs
// anything. Acquisition and descriptor ownership use the same lock machinery.
func OpenDirectoryLock(path string, level LockLevel) (*LockFile, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open lock directory %s: %w", path, err)
	}
	return newLockFileHandle(os.NewFile(uintptr(fd), path), path, level)
}

// openLockInode creates a stable lock inode exactly once, or opens the existing
// winner. Concurrent nonexclusive O_CREAT opens can return ENOENT on Darwin.
// Only EEXIST from exclusive creation permits opening an existing inode; an
// absent lock on an existing-only path is never recreated or retried.
func openLockInode(open func(int) (*os.File, error), create bool) (*os.File, error) {
	if !create {
		return open(unix.O_RDWR)
	}
	f, err := open(unix.O_CREAT | unix.O_EXCL | unix.O_RDWR)
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, os.ErrExist) }) {
		return open(unix.O_RDWR)
	}
	return f, err
}

// validateLockOpen checks an opened lock inode and wraps it. It issues no
// barrier: an open that cannot create the lock only reads it.
func validateLockOpen(f *os.File, path string, level LockLevel) (*LockFile, error) {
	if err := privatefile.Validate(f, false); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return newLockFileHandle(f, path, level)
}

// initializeLock makes a lock inode and its directory entry durable. Every
// open that may create the lock runs it, including one that found an existing
// winner: that winner's creator may have stopped before its own barriers. A
// failure closes the descriptor.
func initializeLock(lock *LockFile, parentBarrier func() error, hooks LockFaultInjector) (resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = prooferr.JoinOutcome(resultErr, lock.CloseIdle())
		}
	}()

	if hooks != nil {
		if err := hooks.OnLockFileBarrier(lock.path); err != nil {
			return err
		}
	}
	if err := diskbarrier.BarrierFile(lock.file); err != nil {
		return fmt.Errorf("syncing initial lock file %s: %w", lock.path, err)
	}
	if hooks != nil {
		if err := hooks.OnLockParentDirBarrier(lock.path); err != nil {
			return err
		}
	}
	if err := parentBarrier(); err != nil {
		return fmt.Errorf("syncing lock parent directory %s: %w", filepath.Dir(lock.path), err)
	}
	return nil
}

func newLockFileHandle(f *os.File, path string, level LockLevel) (_ *LockFile, resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = prooferr.JoinOutcome(resultErr, f.Close())
		}
	}()

	fd := int(f.Fd())
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil {
		return nil, fmt.Errorf("checking FD_CLOEXEC on %s: %w", path, err)
	}
	if flags&unix.FD_CLOEXEC == 0 {
		return nil, fmt.Errorf("lock fd missing FD_CLOEXEC: %s", path)
	}
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err != nil {
		return nil, fmt.Errorf("stat lock fd %s: %w", path, err)
	}
	return &LockFile{
		path:  path,
		level: level,
		file:  f,
		fd:    fd,
		inode: uint64(stat.Ino),
		dev:   uint64(stat.Dev),
	}, nil
}

// TakeExclusiveFile transfers the held kernel lease to descriptor ownership.
// Close on the returned file releases only its reference; inherited children
// retain theirs. The consumed LockFile can no longer issue LOCK_UN.
func (l *LockFile) TakeExclusiveFile() (*os.File, error) {
	if l == nil {
		return nil, os.ErrInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, os.ErrClosed
	}
	if l.opening {
		return nil, task.ErrInvalidPermit
	}
	if !l.isEx || l.shCount != 0 {
		return nil, ErrLockNotHeld
	}
	var visible unix.Stat_t
	if err := unix.Lstat(l.path, &visible); err != nil {
		return nil, fmt.Errorf("verify transferred lock path %s: %w", l.path, err)
	}
	if !l.MatchesIdentity(uint64(visible.Dev), uint64(visible.Ino)) {
		return nil, task.ErrEvidenceFault
	}
	file := l.file
	l.file, l.fd, l.isEx, l.shCount, l.closed = nil, -1, false, 0, true
	return file, nil
}

// MatchesIdentity compares a fresh observation to this descriptor's original inode.
func (l *LockFile) MatchesIdentity(device, inode uint64) bool {
	return l.dev == device && l.inode == inode
}

// Inode returns the recorded filesystem inode for the lock file.
func (l *LockFile) Inode() uint64 {
	return l.inode
}

// Fd returns the underlying file descriptor.
func (l *LockFile) Fd() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.opening || l.closed {
		return -1
	}
	return l.fd
}

// DuplicateHeldFile returns a close-on-exec descriptor for one currently held
// lock. The duplicate shares the same open-file description, so a child can
// retain the kernel lease if the current process exits unexpectedly.
func (l *LockFile) DuplicateHeldFile(name string) (*os.File, error) {
	if l == nil {
		return nil, os.ErrInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, os.ErrClosed
	}
	if l.opening {
		return nil, task.ErrInvalidPermit
	}
	if !l.isEx && l.shCount == 0 {
		return nil, ErrLockNotHeld
	}
	fd, err := unix.FcntlInt(uintptr(l.fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	duplicate := os.NewFile(uintptr(fd), name)
	if duplicate == nil {
		return nil, unix.Close(fd)
	}
	return duplicate, nil
}

// interruptedWaitError retains both historical causes while distinguishing
// a canceled wait from independent contention and cancellation failures.
type interruptedWaitError struct{ cause error }

func (e *interruptedWaitError) Error() string {
	return fmt.Sprintf("%v: %v", task.ErrLockBusy, e.cause)
}
func (e *interruptedWaitError) Unwrap() []error { return []error{task.ErrLockBusy, e.cause} }

// InterruptedWait is for callers that know acquisition did not finish.
// WithLock joins an operation-lock error with maintenance release. Accept
// the sole wait when that release succeeded, never a second cause.
func InterruptedWait(ctx context.Context, err error) bool {
	if ctx == nil || ctx.Err() == nil || prooferr.HasCleanup(err) ||
		errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrStageCleanup) {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		if causes := joined.Unwrap(); len(causes) == 1 {
			err = causes[0]
		}
	}
	wait, ok := errors.AsType[*interruptedWaitError](err)
	return ok && prooferr.ExactCause(err, wait) && prooferr.ExactCause(wait.cause, ctx.Err())
}

func (l *LockFile) waitLockBusy(ctx context.Context) error {
	if ctx == nil {
		return task.ErrLockBusy
	}
	l.mu.Unlock()
	defer l.mu.Lock()
	select {
	case <-ctx.Done():
		return &interruptedWaitError{cause: ctx.Err()}
	case <-time.After(10 * time.Millisecond):
		return nil
	}
}

func (l *LockFile) flockUnlock() error {
	for {
		err := l.flock(unix.LOCK_UN)
		if err == nil {
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err
	}
}

// LockSHNonblocking attempts to acquire a shared lock without blocking.
func (l *LockFile) LockSHNonblocking() error {
	return l.lock(lockWait{nonblocking: true}, lockModeShared)
}

// LockEXNonblocking attempts to acquire an exclusive lock without blocking.
func (l *LockFile) LockEXNonblocking() error {
	return l.lock(lockWait{nonblocking: true}, lockModeExclusive)
}

// LockSHNonblockingContext attempts a shared lock once after honoring caller
// cancellation. It never waits for a conflicting lease.
func (l *LockFile) LockSHNonblockingContext(ctx context.Context) error {
	if ctx == nil {
		return task.ErrInvalidPermit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.lock(lockWait{ctx: ctx, nonblocking: true}, lockModeShared)
}

// LockEXNonblockingContext attempts an exclusive lock once after honoring
// caller cancellation. It never waits for a conflicting lease.
func (l *LockFile) LockEXNonblockingContext(ctx context.Context) error {
	if ctx == nil {
		return task.ErrInvalidPermit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.lock(lockWait{ctx: ctx, nonblocking: true}, lockModeExclusive)
}

// LockSH acquires a shared advisory lease. If another shared lease is already held on this descriptor,
// it increments the local lease count without calling unlock.
func (l *LockFile) LockSH(ctx context.Context) error {
	return l.lock(lockWait{ctx: ctx, nonblocking: ctx == nil}, lockModeShared)
}

func (l *LockFile) lock(wait lockWait, mode lockMode) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	for {
		attempt, err := l.tryLock(mode)
		if err != nil {
			return err
		}
		switch attempt {
		case lockAttemptAcquired:
			return nil
		case lockAttemptRetry:
			continue
		case lockAttemptBusy:
			if wait.nonblocking {
				return task.ErrLockBusy
			}
			if err = l.waitLockBusy(wait.ctx); err != nil {
				return err
			}
		}
	}
}

// LockEX acquires an exclusive advisory lock. It will not upgrade an active shared lease
// and fails with ErrLockBusy if ctx is nil (nonblocking) or when timed out.
func (l *LockFile) LockEX(ctx context.Context) error {
	return l.lock(lockWait{ctx: ctx, nonblocking: ctx == nil}, lockModeExclusive)
}

func (l *LockFile) tryLock(mode lockMode) (lockAttempt, error) {
	if l.closed {
		return lockAttemptAcquired, os.ErrClosed
	}
	if mode == lockModeShared {
		if l.isEx {
			return lockAttemptBusy, nil
		}
		if l.shCount > 0 {
			l.shCount++
			return lockAttemptAcquired, nil
		}
	} else if l.shCount > 0 || l.isEx {
		return lockAttemptBusy, nil
	}

	operation, label := unix.LOCK_SH|unix.LOCK_NB, "SH"
	if mode == lockModeExclusive {
		operation, label = unix.LOCK_EX|unix.LOCK_NB, "EX"
	}
	err := l.flock(operation)
	if err == nil {
		if mode == lockModeExclusive {
			l.isEx = true
		} else {
			l.shCount = 1
		}
		return lockAttemptAcquired, nil
	}
	if errors.Is(err, unix.EINTR) {
		return lockAttemptRetry, nil
	}
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
		return lockAttemptBusy, nil
	}
	return lockAttemptAcquired, fmt.Errorf("flock %s %s: %w", label, l.path, err)
}

// Unlock decrements a shared lease or releases an exclusive lock.
// The kernel flock is only released when all shared leases have been released.
// When releasing the exclusive lock or the last shared lease fails, the
// LockFile keeps that ownership and returns the wrapped error: the caller still
// owns the lease and may retry Unlock, or Close the descriptor. Retention is
// conservative; the error does not prove that the kernel still holds the lock.
func (l *LockFile) Unlock() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.isEx {
		if err := l.flockUnlock(); err != nil {
			return fmt.Errorf("unlock EX %s: %w", l.path, err)
		}
		l.isEx = false
		return nil
	}

	switch {
	case l.shCount > 1:
		l.shCount--
	case l.shCount == 1:
		if err := l.flockUnlock(); err != nil {
			return fmt.Errorf("unlock SH %s: %w", l.path, err)
		}
		l.shCount = 0
	}

	return nil
}

// Close releases any held lock and closes the lock file descriptor without unlinking the file.
func (l *LockFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.isEx || l.shCount > 0 {
		if err := l.flockUnlock(); err != nil {
			return fmt.Errorf("unlock on close %s: %w", l.path, err)
		}
		l.isEx = false
		l.shCount = 0
	}
	if l.closed {
		return nil
	}
	l.closed = true
	return l.file.Close()
}

// LockFaultInjector supplies deterministic syscall failures to lock unit tests.
// All successful operations still execute the actual kernel primitive.
type LockFaultInjector interface {
	OnLockFileBarrier(path string) error
	OnLockParentDirBarrier(path string) error
	OnFlock(path string, operation int) error
}

// LockOpenObserver is an optional sync point for lock unit tests: it sees
// every rooted lock open, creating or not, before any initialization
// barrier. OnFlock reports acquisitions, and one open acquires many times, so
// a test that must act on a particular open implements this. It is not a
// barrier; an error fails the open.
type LockOpenObserver interface {
	OnLockOpen(path string) error
}

func (l *LockFile) flock(operation int) error {
	if l.faultSource != nil {
		if hooks := l.faultSource(); hooks != nil {
			if err := hooks.OnFlock(l.path, operation); err != nil {
				return err
			}
		}
	}
	return unix.Flock(l.fd, operation)
}

// CloseIdle refuses an active lease without disturbing its holder.
func (l *LockFile) CloseIdle() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	if l.isEx || l.shCount != 0 {
		return task.ErrLockBusy
	}
	l.closed = true
	return l.file.Close()
}
