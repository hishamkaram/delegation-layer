package filelease

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"golang.org/x/sys/unix"
)

// Rooted binds one Store-selected path to its opener and current fault hooks.
// The opener verifies private metadata. Only the hooks survive construction.
type Rooted struct {
	Open    func(flags int) (*os.File, error)
	Observe func(path string) error
	Hooks   func() LockFaultInjector
}

// OpenRooted initializes every possible creator, including an existing winner.
func OpenRooted(path string, level LockLevel, source Rooted, parentBarrier func() error) (*Opening, error) {
	lock, err := source.open(path, level, true)
	if err != nil {
		return nil, err
	}
	if err = initializeLock(lock, parentBarrier, source.Hooks()); err != nil {
		return nil, err
	}
	return begin(lock), nil
}

// OpenExistingRooted never creates, repairs or synchronizes the lock.
func OpenExistingRooted(path string, level LockLevel, source Rooted) (*Opening, error) {
	lock, err := source.open(path, level, false)
	if err != nil {
		return nil, err
	}
	return begin(lock), nil
}

func (r Rooted) open(path string, level LockLevel, create bool) (*LockFile, error) {
	f, err := openLockInode(r.Open, create)
	if err != nil {
		return nil, err
	}
	lock, err := validateLockOpen(f, path, level)
	if err != nil {
		return nil, err
	}
	if err = r.Observe(path); err != nil {
		return nil, prooferr.JoinOutcome(err, lock.CloseIdle())
	}
	lock.faultSource = r.Hooks
	return lock, nil
}

// OpenExclusiveProbe opens private scratch only. A competing entry is a
// failure, never a winner, and no persistent lock is being initialized.
func OpenExclusiveProbe(path string, open func(string, int) (*os.File, error), hooks func() LockFaultInjector) (*Opening, error) {
	f, err := open(path, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR)
	if err != nil {
		return nil, err
	}
	lock, err := newLockFileHandle(f, path, LockLevelNone)
	if err != nil {
		return nil, err
	}
	lock.faultSource = hooks
	return begin(lock), nil
}
