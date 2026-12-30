package taskdir

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// TaskDir owns independent lock descriptors. Execution authority is never
// reconstructed from a pathname or transferred to another opened TaskDir.
type TaskDir struct {
	store          *Store
	TaskID         string
	Dir            string
	admissionLock  *filelease.LockFile
	runLock        *filelease.LockFile
	mu             sync.Mutex
	runnerLease    *RunnerLease
	admissionLease *AdmissionLease
	closed         bool
	// preparedSnapshot is installed only for the duration of one closure
	// candidate read by that read's goroutine; see withPreparedSetSnapshot.
	preparedSnapshot *preparedSetSnapshot
}

func (s *Store) newTaskHandle(id string, createLocks bool) (*TaskDir, error) {
	td, run, err := s.beginTaskHandle(id, createLocks)
	if err != nil {
		return nil, err
	}
	if _, err = run.Publish(); err != nil {
		return nil, errors.Join(err, run.Discard(), td.admissionLock.CloseIdle())
	}
	return td, nil
}

func (s *Store) beginTaskHandle(id string, createLocks bool) (*TaskDir, *filelease.Opening, error) {
	openLock := s.openExistingLock
	if createLocks {
		openLock = s.openLock
	}
	dir := filepath.Join(s.Root, "tasks", id)
	adm, err := openLock(filepath.Join(dir, ".admission.lock"), filelease.LockLevelAdmission)
	if err != nil {
		return nil, nil, err
	}
	run, err := s.openRootedLock(filepath.Join(dir, ".run.lock"), filelease.LockLevelRun, createLocks, s.lockHooks)
	if err != nil {
		return nil, nil, errors.Join(err, adm.CloseIdle())
	}
	return &TaskDir{store: s, TaskID: id, Dir: dir, admissionLock: adm, runLock: run.Borrow()}, run, nil
}

func (s *Store) OpenTask(id string) (*TaskDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.newTaskHandle(id, false)
}

func (td *TaskDir) Close() error {
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.closed {
		return nil
	}
	if td.runnerLease != nil {
		if err := td.runnerLease.Release(); err != nil {
			return err
		}
	}
	if td.admissionLease != nil {
		if err := td.admissionLease.Release(); err != nil {
			return err
		}
	}
	if err := td.runLock.CloseIdle(); err != nil {
		return err
	}
	if err := td.admissionLock.CloseIdle(); err != nil {
		return err
	}
	td.closed = true
	return nil
}

// RunnerLeaseReleased checks the run lease without waiting. A busy run lease
// means a budget-stop handoff is durable but the runner has not finished
// releasing its execution authority yet. The probe is shared, so two readers at
// the same moment do not take each other for the runner.
func (td *TaskDir) RunnerLeaseReleased() (released bool, resultErr error) {
	if td == nil || td.runLock == nil {
		return false, task.ErrInvalidPermit
	}
	return td.lockFree(td.runLock)
}

func (td *TaskDir) lockFree(lock *filelease.LockFile) (free bool, resultErr error) {
	if td.store == nil || td.store.maintLock == nil {
		return false, task.ErrInvalidPermit
	}
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		if errors.Is(err, task.ErrLockBusy) {
			return false, nil
		}
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	if err := lock.LockSHNonblocking(); err != nil {
		if errors.Is(err, task.ErrLockBusy) {
			return false, nil
		}
		return false, err
	}
	if err := lock.Unlock(); err != nil {
		return false, err
	}
	return true, nil
}
