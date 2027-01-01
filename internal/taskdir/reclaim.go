package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
	"golang.org/x/sys/unix"
)

// ReclaimPending names a trash entry that was preserved, with a stable reason.
// Cause is the concrete failure behind a preserving reason that has one, such
// as an unreadable retirement record; it is nil otherwise.
type ReclaimPending struct {
	Name   string
	Reason string
	Cause  error
}

const (
	ReclaimPendingBusy             = "busy"
	ReclaimPendingRecordMissing    = "retirement_record_missing"
	ReclaimPendingRecordUnreadable = "retirement_record_unreadable"
	ReclaimPendingIdentityMismatch = "identity_mismatch"
	ReclaimPendingUnrecognized     = "unrecognized_entry"
)

// ReclaimResult lists reclaimed task IDs and preserved entries of one bounded
// pass. Last is the greatest entry name the pass visited; More reports that
// entries sorting after Last remain unvisited.
type ReclaimResult struct {
	Reclaimed []string
	Pending   []ReclaimPending
	Last      string
	More      bool
}

// ReclaimRetiredTasksContext removes retired directories from retention
// trash, visiting at most limit entries whose names sort after after, in name
// order, and stopping early once budget has elapsed after the first entry. Each entry is removed only under its per-ID namespace lease, with a
// valid retirement record whose recorded identity matches the entry, after the
// record and both rename parents are proven durable; a failed proof returns
// prooferr.ErrUncertainDurability and removes nothing. Anything else is preserved
// and reported. Passing the result's Last as after continues
// the scan; it is resumable after any interruption.
func (s *Store) ReclaimRetiredTasksContext(ctx context.Context, after string, limit int, budget time.Duration) (result ReclaimResult, resultErr error) {
	if ctx == nil {
		return result, task.ErrInvalidPermit
	}
	if limit < 1 || budget <= 0 {
		return result, fmt.Errorf("%w: reclaim limit and budget must be positive", task.ErrInvariantFault)
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return result, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	names, err := s.retentionTrashNames()
	if err != nil {
		return result, err
	}
	start, visited := slices.BinarySearch(names, after)
	if visited {
		start++
	}
	names = names[start:]
	if len(names) > limit {
		names, result.More = names[:limit], true
	}
	started := time.Now()
	for i, name := range names {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		// The budget is a target: the pass always visits one entry, then
		// stops at the first boundary past it and resumes after Last.
		if i > 0 && time.Since(started) >= budget {
			result.More = true
			break
		}
		result.Last = name
		reason, cause, reclaimErr := s.reclaimRetiredTaskContext(ctx, name)
		if reclaimErr != nil {
			// A namespace cleanup fault ends the pass; the record read failure
			// behind a preserving reason stays beside it.
			return result, errors.Join(reclaimErr, cause)
		}
		if reason != "" {
			result.Pending = append(result.Pending, ReclaimPending{Name: name, Reason: reason, Cause: cause})
			continue
		}
		result.Reclaimed = append(result.Reclaimed, name)
	}
	return result, nil
}

// retentionTrashNames lists the sorted trash entries without stray files.
// Retired tasks are directories named by identities.
func (s *Store) retentionTrashNames() ([]string, error) {
	trash, err := s.openDir(retentionpath.Removed(s.Root))
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := trash.Readdirnames(-1)
	names = slices.DeleteFunc(names, func(name string) bool {
		stray, typeErr := strayfile.BesideIdentities(trash, name)
		return typeErr == nil && stray
	})
	if err = errors.Join(err, trash.Close()); err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

// reclaimRetiredTaskContext removes one trash entry or names why it is
// preserved. An unreadable retirement record keeps the entry and returns the
// read failure as the pending cause, so the run reports what was unreadable.
func (s *Store) reclaimRetiredTaskContext(ctx context.Context, name string) (reason string, cause, resultErr error) {
	if recordid.ValidateTaskID(name) != nil {
		return ReclaimPendingUnrecognized, nil, nil
	}
	namespace, err := s.taskNamespaceContext(ctx, name)
	if retirementobservation.Busy(err, err != nil && CleanupFault(err)) {
		return ReclaimPendingBusy, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.closeNamespace(namespace)) }()
	record, err := s.ReadTaskRetirementContext(ctx, name)
	if prooferr.ContextInterruptionOnly(err) {
		return "", nil, err
	}
	if err != nil {
		return ReclaimPendingRecordUnreadable, err, nil
	}
	if record == nil {
		return ReclaimPendingRecordMissing, nil, nil
	}
	reason, err = s.reclaimRecordedTrashEntry(name, record)
	return reason, nil, err
}

// reclaimRecordedTrashEntry removes the trash entry matching record. The
// caller holds the per-ID namespace lease.
func (s *Store) reclaimRecordedTrashEntry(name string, record *taskretirement.TaskRetirementRecord) (reason string, resultErr error) {
	trashPath := retentionpath.Removed(s.Root)
	trash, err := s.openDir(trashPath)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, trash.Close()) }()
	var entry, parent unix.Stat_t
	if err = unix.Fstat(int(trash.Fd()), &parent); err != nil {
		return "", err
	}
	err = unix.Fstatat(int(trash.Fd()), name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	if task.RecordAbsent(err) {
		return "", s.acknowledgeRetirementDirectory(trashPath)
	}
	if err != nil {
		return "", err
	}
	if !privatestat.DirectoryMatches(&entry, &parent, record.Source.Inode) || privatestat.Check(&entry, os.Geteuid(), true) != privatestat.Accepted {
		return ReclaimPendingIdentityMismatch, nil
	}
	if err = s.proveRetirementCommitted(); err != nil {
		return "", err
	}
	if err = s.retirementHook(func(injector RetirementInjector) error {
		return injector.OnRetirementReclaim(filepath.Join(trashPath, name))
	}); err != nil {
		return "", err
	}
	if err = s.removeTrashEntry(trash, name); err != nil {
		return "", err
	}
	return "", s.acknowledgeRetirementDirectory(trashPath)
}

// removeTrashEntry removes name below the validated trash directory through an
// os.Root that must identify that same directory.
func (s *Store) removeTrashEntry(trash *os.File, name string) (resultErr error) {
	root, err := s.rootHandle.OpenRoot(retentionpath.Removed(""))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	held, err := trash.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, held) {
		return fmt.Errorf("%w: retention trash was replaced", taskretirement.ErrTaskRetirementConflict)
	}
	return root.RemoveAll(name)
}

// PendingRetirementReclamationContext counts the retired entries in retention
// trash. It creates nothing; an absent trash directory counts nothing.
func (s *Store) PendingRetirementReclamationContext(ctx context.Context) (int, error) {
	if ctx == nil {
		return 0, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	names, err := s.retentionTrashNames()
	return len(names), err
}
