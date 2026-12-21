package taskdir

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func (s *Store) openLock(path string, level filelease.LockLevel) (*filelease.LockFile, error) {
	opening, err := s.openRootedLock(path, level, true, s.lockHooks)
	if err != nil {
		return nil, err
	}
	return opening.Publish()
}

func (s *Store) openExistingLock(path string, level filelease.LockLevel) (*filelease.LockFile, error) {
	opening, err := s.openRootedLock(path, level, false, s.lockHooks)
	if err != nil {
		return nil, err
	}
	return opening.Publish()
}

// openLazyLock opens a lock that its first user creates and every later user
// reopens: an existing lock is reopened without a barrier, and only an absent
// one takes the creating open and its initialization. It is for a lock whose
// loss costs nothing but its re-creation; the caller states why at its site.
func (s *Store) openLazyLock(path string, level filelease.LockLevel) (*filelease.LockFile, error) {
	lock, err := s.openExistingLock(path, level)
	if !task.RecordAbsent(err) {
		return lock, err
	}
	return s.openLock(path, level)
}

func (s *Store) openRootedLock(path string, level filelease.LockLevel, create bool, hooks func() filelease.LockFaultInjector) (_ *filelease.Opening, resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = recordfault.Fact(s.Root, s.RootID, path, resultErr)
		}
	}()

	source := filelease.Rooted{
		Open:    func(flags int) (*os.File, error) { return s.openFile(path, flags) },
		Observe: s.observeLockOpen,
		Hooks:   hooks,
	}
	if !create {
		return filelease.OpenExistingRooted(path, level, source)
	}
	return filelease.OpenRooted(path, level, source, func() error { return s.barrierDir(filepath.Dir(path)) })
}

func (s *Store) observeLockOpen(path string) error {
	if observer, ok := s.faultInjector.(filelease.LockOpenObserver); ok {
		return observer.OnLockOpen(path)
	}
	return nil
}

func (s *Store) lockHooks() filelease.LockFaultInjector {
	hooks, ok := s.faultInjector.(filelease.LockFaultInjector)
	if !ok {
		return nil
	}
	return hooks
}
