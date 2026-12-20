package taskdir

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/remoteuse"
)

type RemoteDataUse struct {
	owner   *Store
	journal *ControlDir
	lease   *RemoteByteLease
	record  remoteuse.Record
}

// BeginRemoteDataUse protects preparation before any provider inspection, then
// Register publishes the durable dependency immediately before task creation.
func (s *Store) BeginRemoteDataUse(ctx context.Context, request taskspec.TaskRecord) (use *RemoteDataUse, resultErr error) {
	loc, managed, err := remotedata.Classify(request.CanonicalCwd)
	if err != nil || !managed {
		return nil, err
	}
	if remoteuse.OwnsInputWorkspace(s.Root, s.RootID, loc, request) {
		return nil, nil
	}
	owner, err := OpenStoreWithPredicatesContext(ctx, loc.Root, s.predicates)
	if err != nil {
		return nil, err
	}
	use = &RemoteDataUse{owner: owner, record: remoteuse.Record{Root: s.Root, RootID: s.RootID, TaskID: request.TaskID, Cwd: request.CanonicalCwd}}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, use.Close())
			use = nil
		}
	}()
	if owner.RootID != loc.RootID {
		return use, taskfault.ErrIdentityMismatch
	}
	if err = validateRemoteUseOwner(ctx, owner, loc); err != nil {
		return use, err
	}
	use.lease, err = owner.AcquireRemoteByteUse(ctx, loc.TaskID, loc.Role == remotedata.Origin, false)
	if err != nil {
		return use, err
	}
	use.journal, err = owner.openRemoteDataJournal(ctx, loc.TaskID, loc.Role == remotedata.Origin, false)
	if err != nil {
		return use, err
	}
	err = use.journal.WithLock(ctx, func(tx *ControlTransaction) error { return remoteDataNotRetired(tx) })
	return use, err
}

func remoteDataNotRetired(tx *ControlTransaction) error {
	// The tombstone's schema belongs to the retirement owner; only its
	// presence matters here.
	var tombstone json.RawMessage
	if err := tx.Read("retirement.json", &tombstone); err != nil {
		if task.RecordAbsent(err) {
			return nil
		}
		return err
	}
	// The refusal rests on the tombstone, whose publisher may have stopped
	// before its barrier.
	return tx.Refuse(ErrRemoteDataRetired)
}

func (u *RemoteDataUse) Register(ctx context.Context) error {
	if u == nil {
		return nil
	}
	name, err := remoteuse.Name(u.record)
	if err != nil {
		return err
	}
	return u.journal.WithLock(ctx, func(tx *ControlTransaction) error {
		if e := remoteDataNotRetired(tx); e != nil {
			return e
		}
		_, e := tx.Put(name, u.record)
		return e
	})
}

type RemoteUseCleanupError struct {
	use   *RemoteDataUse
	cause error
}

func (e *RemoteUseCleanupError) Error() string {
	return "remote data use cleanup incomplete: " + e.cause.Error()
}
func (e *RemoteUseCleanupError) Unwrap() error         { return e.cause }
func (e *RemoteUseCleanupError) RetainedStore() *Store { return e.use.owner }
func (e *RemoteUseCleanupError) RetryClose() error     { return e.use.Close() }
func (u *RemoteDataUse) Close() error {
	if u == nil {
		return nil
	}
	if u.journal != nil {
		if err := u.journal.Close(); err != nil {
			return &RemoteUseCleanupError{u, err}
		}
		u.journal = nil
	}
	if u.lease != nil {
		if err := u.lease.Close(); err != nil {
			return &RemoteUseCleanupError{u, err}
		}
		u.lease = nil
	}
	if u.owner != nil {
		if err := u.owner.Close(); err != nil {
			return &RemoteUseCleanupError{u, err}
		}
		u.owner = nil
	}
	return nil
}

func validateRemoteUseOwner(ctx context.Context, owner *Store, loc remotedata.Location) error {
	if loc.Role == remotedata.Origin {
		return validateRemoteSnapshotOwner(ctx, owner, loc)
	}
	return validateRemoteDestinationOwner(owner, loc)
}

func validateRemoteSnapshotOwner(ctx context.Context, owner *Store, loc remotedata.Location) (resultErr error) {
	journal, err := owner.OpenRemoteReferenceContext(ctx, loc.TaskID, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	// A consumer task is created in this snapshot on these records, so the
	// transaction proves them before the owner is accepted.
	return journal.WithLock(ctx, func(tx *ControlTransaction) error {
		// The records' schemas belong to the snapshot owner; only their
		// presence matters here.
		for _, name := range []string{"manifest-ready.json", "frozen.json"} {
			var record json.RawMessage
			if err := tx.Read(name, &record); err != nil {
				return tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, err))
			}
		}
		var layout taskremote.RemoteOriginLayout
		err := tx.Read("origin-layout.json", &layout)
		if task.RecordAbsent(err) {
			layout.StorageLayout = taskremote.RemoteDataLegacy
		} else if err != nil {
			return err
		}
		if layout.StorageLayout != loc.Layout {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return nil
	})
}

func validateRemoteDestinationOwner(owner *Store, loc remotedata.Location) (resultErr error) {
	td, err := owner.OpenTask(loc.TaskID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	request, _, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	// A consumer task is created in this owner's workspace on the owner's
	// prepared records, which no barrier of the use journal covers. They are
	// proven before any verdict is decided from them.
	if err = owner.acknowledgeDirectory(td.Dir); err != nil {
		return err
	}
	return remoteuse.MatchDestination(request, loc)
}
