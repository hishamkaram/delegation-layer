package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// privateDirectoryIDs lists the sorted canonical identities of the private
// directories directly under one root-level directory while holding the
// shared maintenance lease. kind names the entries in refusals. An absent
// parent lists nothing and creates nothing; an entry that is not a canonical
// identity naming a private directory is refused rather than omitted.
func (s *Store) privateDirectoryIDs(ctx context.Context, directory, kind string) (ids []string, resultErr error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return nil, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, s.maintLock.Unlock())
		if resultErr != nil {
			ids = nil
		}
	}()
	return s.scanPrivateDirectoryIDs(ctx, filepath.Join(s.Root, directory), kind)
}

func (s *Store) scanPrivateDirectoryIDs(ctx context.Context, parent, kind string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := s.openDir(parent)
	if dirscan.Absent(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids := []string{}
	canceled := func() error { return ctx.Err() }
	// The shared scanner owns Close and joins it with every other fault.
	if err = dirscan.Scan(canceled, dir, func(name string) error {
		if candidateErr := s.requirePrivateDirectoryCandidate(parent, name, kind); candidateErr != nil {
			// A task retired after enumeration is no longer a candidate.
			candidateErr = s.classifyScanCandidate(ctx, parent, name, candidateErr)
			if prooferr.DecisionIs(candidateErr, taskretirement.ErrTaskPruned) {
				return nil
			}
			return candidateErr
		}
		ids = append(ids, name)
		return nil
	}); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

// requirePrivateDirectoryCandidate admits one parent entry only when its name
// is a canonical identity and it opens as a private directory without
// following a symlink. It never reads the entry's records.
func (s *Store) requirePrivateDirectoryCandidate(parent, name, kind string) error {
	if err := recordid.ValidateTaskID(name); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unexpected %s entry %q: %w", kind, name, err))
	}
	dir, err := s.openDir(filepath.Join(parent, name))
	if err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("%s entry %q is not a private directory: %w", kind, name, err))
	}
	return dir.Close()
}

// TaskIDs lists the sorted identities of existing task directories through
// the pinned root. Each name is only a read-only candidate, never release
// authority: the task's own records remain authoritative, and a partially
// created directory without its locks or records is still listed. It reads no
// task record and creates no directory, file or lock; an absent tasks parent
// lists nothing. Any entry that is not a canonical identity naming a private
// directory, including a symlink, is refused rather than omitted.
func (s *Store) TaskIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, "tasks", "task")
}

// WorkspaceOperationIDs lists the sorted identities of existing workspace
// operation directories through the pinned root. Each name is only a
// candidate index: the operation's own request record remains authoritative,
// and a directory whose request is not yet committed is still listed. An
// absent operations parent lists nothing and creates nothing. Any entry that
// is not a canonical identity naming a private directory, including a
// symlink, is refused rather than omitted.
func (s *Store) WorkspaceOperationIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, workspacepath.OperationsDirectory, "workspace operation")
}

// WorkspaceResourceIDs lists sorted physical candidates, including orphan and
// partial directories. It creates nothing and reads no inventory/request/state
// records. Workspace policy compares these candidates with its committed
// inventory; neither directory presence nor absence proves closure or custody.
// Malformed, unsafe and symlink entries refuse the whole listing.
func (s *Store) WorkspaceResourceIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, "workspaces", "workspace resource")
}

// InspectionOperationIDs lists sorted candidates from the pinned root, including
// partial directories and orphan requests. It neither reads operation records
// nor creates storage. Operation records remain the sole closure authority.
// Missing parents list nothing; malformed, unsafe or symlink entries refuse the
// entire listing rather than hide possible active work.
func (s *Store) InspectionOperationIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, "inspections", "inspection operation")
}

// TaskEntryExists reports whether the name tasks/<id> is present in the store.
// It is a read-only observation: it creates no directory or lock, writes
// nothing, and never follows the entry or its parent. A directory, a partial
// directory missing its lock files, a regular file, or a symlink (including a
// dangling one) at that name all report true. A missing tasks directory
// reports false.
//
// The result is name presence only. It does not prove the entry is a prepared
// task, that its records are valid, or that the caller may execute it; use
// OpenTask and the validated readers for that. It is also a point-in-time
// observation, not an atomic absence claim: a concurrent CreateTask can make a
// false result stale at once, so a caller must still rely on CreateTask's
// create-once recovery and treat an explicit task ID that races as unknown.
//
// An invalid ID, a closed store, an unsafe or replaced tasks directory, and any
// other read failure return a non-nil error and never report absence.
func (s *Store) TaskEntryExists(id string) (bool, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return false, err
	}
	exists, err := s.entryExists(filepath.Join(s.Root, "tasks", id))
	if task.RecordAbsent(err) {
		// entryExists maps a missing leaf to (false, nil), so a not-exist error
		// here means the tasks directory itself is absent.
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("observe task entry %s: %w", id, err)
	}
	return exists, nil
}

// WorkspaceRegistryEntryExistsContext observes whether one root workspace
// registry record name exists, without a registry lease or any creation. The
// workspace journal owns the names and their meaning.
func (s *Store) WorkspaceRegistryEntryExistsContext(ctx context.Context, name string) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := recordcodec.ValidateName(name); err != nil {
		return false, err
	}
	exists, err := s.entryExists(filepath.Join(s.Root, "workspace-registry", name))
	if dirscan.Absent(err) {
		return false, nil
	}
	return exists, err
}
