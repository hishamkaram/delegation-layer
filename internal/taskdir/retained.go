package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

var ErrRemoteDataRetired = prooferr.NewVerdict("remote data has been retired")

// RemoteByteLease excludes retirement while bytes are in use. It confers no
// task admission or process-lifetime authority. Close before its borrowed Store.
type RemoteByteLease struct {
	store       *Store
	lock        *filelease.LockFile
	maintenance bool
	unlocked    bool
}

type RemoteByteCleanupError struct {
	lease *RemoteByteLease
	cause error
}

func (e *RemoteByteCleanupError) Error() string {
	return "remote byte lease cleanup incomplete: " + e.cause.Error()
}
func (e *RemoteByteCleanupError) Unwrap() error         { return e.cause }
func (e *RemoteByteCleanupError) RetainedStore() *Store { return e.lease.store }
func (e *RemoteByteCleanupError) RetryClose() error     { return e.lease.Close() }

func (s *Store) AcquireRemoteByteUse(ctx context.Context, id string, origin, exclusive bool) (lease *RemoteByteLease, resultErr error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	journal, err := s.openRemoteDataJournal(ctx, id, origin, true)
	if err != nil {
		return nil, err
	}
	if err = journal.Close(); err != nil {
		return nil, err
	}
	lease = &RemoteByteLease{store: s}
	if err = s.maintLock.LockSH(ctx); err != nil {
		return nil, err
	}
	lease.maintenance = true
	family := "remote-inputs"
	if origin {
		family = "remote-refs"
	}
	lease.lock, err = s.openLock(filepath.Join(s.Root, family, id, ".byte-use.lock"), filelease.LockLevelNone)
	if err == nil {
		if exclusive {
			err = lease.lock.LockEXNonblockingContext(ctx)
		} else {
			err = lease.lock.LockSH(ctx)
		}
	}
	if err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

func (l *RemoteByteLease) Close() error {
	if l == nil {
		return nil
	}
	if l.lock != nil {
		if !l.unlocked {
			if err := l.lock.Unlock(); err != nil {
				return &RemoteByteCleanupError{l, err}
			}
			l.unlocked = true
		}
		if err := l.lock.Close(); err != nil {
			return &RemoteByteCleanupError{l, err}
		}
		l.lock = nil
	}
	if l.maintenance {
		if err := l.store.maintLock.Unlock(); err != nil {
			return &RemoteByteCleanupError{l, err}
		}
		l.maintenance = false
	}
	return nil
}

func (s *Store) openRemoteDataJournal(ctx context.Context, id string, origin, create bool) (*ControlDir, error) {
	if origin {
		return s.OpenRemoteReferenceContext(ctx, id, create)
	}
	return s.OpenRemoteInputJournalContext(ctx, id, create)
}
