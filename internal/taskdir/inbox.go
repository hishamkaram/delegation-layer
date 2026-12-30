package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// inboxLockName is held by the runner for as long as it reads messages. Nobody
// else ever takes it exclusively, so unlike the run lock it answers one
// question: can a message still be delivered?
const inboxLockName = ".inbox.lock"

// openInbox must succeed before the first message can be saved.
func (td *TaskDir) openInbox() error {
	inbox, err := td.store.openRootedLock(filepath.Join(td.Dir, inboxLockName), filelease.LockLevelRun, true, td.store.lockHooks)
	if err != nil {
		return err
	}
	if err = inbox.Borrow().LockEXNonblocking(); err != nil {
		return errors.Join(err, inbox.Discard())
	}
	state, err := td.ownedRunner()
	if err != nil {
		return errors.Join(err, inbox.Discard())
	}
	defer state.mu.Unlock()
	state.inbox = inbox
	return nil
}

// CloseInbox ends message delivery for good. A runner calls it as soon as it
// can deliver no more, which can be long before it lets go of the task.
func (td *TaskDir) CloseInbox() error {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	return state.closeInbox()
}

// closeInbox is called only while the shared state mutex is held. The inbox was
// never published, so closing its descriptor frees it even if the unlock fails.
func (s *leaseState) closeInbox() error {
	if s.inbox == nil {
		return nil
	}
	inbox := s.inbox
	s.inbox = nil
	return errors.Join(inbox.Borrow().Unlock(), inbox.Discard())
}

// inboxClosed reports that no runner reads messages any more. The lock is
// absent when an older release runs the task. Callers wait for the journal's
// ready record first: before it, a look could compete with openInbox.
func (td *TaskDir) inboxClosed() (closed bool, resultErr error) {
	inbox, err := td.store.openExistingLock(filepath.Join(td.Dir, inboxLockName), filelease.LockLevelRun)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, inbox.Close()) }()
	if err = inbox.LockSHNonblocking(); errors.Is(err, task.ErrLockBusy) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, inbox.Unlock()
}
