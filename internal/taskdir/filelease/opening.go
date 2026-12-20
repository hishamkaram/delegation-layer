package filelease

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Opening owns the sole descriptor until a rooted open is published or
// discarded. All copies share the lease mutex and the same terminal decision.
type Opening struct{ lock *LockFile }

func begin(lock *LockFile) *Opening {
	lock.opening = true
	return &Opening{lock: lock}
}

// Borrow is for synchronous construction only. An unpublished lock cannot
// expose, duplicate or transfer its descriptor.
func (o *Opening) Borrow() *LockFile { return o.lock }

// Publish ends private custody. Only an idle lock can pass to a shared owner.
func (o *Opening) Publish() (*LockFile, error) {
	l := o.lock
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.opening || l.closed {
		return nil, os.ErrClosed
	}
	if l.shCount != 0 || l.isEx {
		return nil, task.ErrLockBusy
	}
	l.opening = false
	return l, nil
}

// Discard consumes the last private reference even when the operation's
// explicit Unlock failed. The caller reports that error independently.
// Never retry a descriptor close, including one that reported a failure.
func (o *Opening) Discard() error {
	l := o.lock
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.opening || l.closed {
		return os.ErrClosed
	}
	if l.shCount > 1 {
		return task.ErrLockBusy
	}
	l.opening, l.closed, l.isEx, l.shCount, l.fd = false, true, false, 0, -1
	return l.file.Close()
}
