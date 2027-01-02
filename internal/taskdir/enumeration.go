package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// Folders directly in the state root whose entries are named by identities.
const (
	tasksDirectory       = "tasks"
	inspectionsDirectory = "inspections"
	workspacesDirectory  = "workspaces"
)

// entryKind says in words what one of these folders holds.
func entryKind(folder string) string {
	switch folder {
	case tasksDirectory:
		return "task"
	case inspectionsDirectory:
		return "inspection operation"
	case workspacepath.OperationsDirectory:
		return "workspace operation"
	case workspacesDirectory:
		return "workspace resource"
	default:
		return folder
	}
}

// privateDirectoryIDs lists the sorted canonical identities of the private
// directories directly under one root-level folder while holding the shared
// maintenance lease. An absent folder lists nothing and creates nothing;
// checkPrivateDirectoryEntry decides about every entry.
func (s *Store) privateDirectoryIDs(ctx context.Context, folder string) (ids []string, resultErr error) {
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
	return s.scanPrivateDirectoryIDs(ctx, folder)
}

func (s *Store) scanPrivateDirectoryIDs(ctx context.Context, folder string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := s.openIdentityFolder(folder)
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
		listed, candidateErr := s.scanCandidate(ctx, dir, folder, name)
		if listed && candidateErr == nil {
			ids = append(ids, name)
		}
		return candidateErr
	}); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

// openIdentityFolder opens a root-level folder whose entries are named by
// identities. It opens the state root first, so a refusal blames the folder
// only for its own state.
func (s *Store) openIdentityFolder(folder string) (*os.File, error) {
	root, err := s.openDir(s.Root)
	if err != nil {
		return nil, err
	}
	dir, err := privatefile.OpenDirectoryAt(root, folder, filepath.Join(s.Root, folder))
	dir, err = privatefile.FinishOpen(root, dir, err)
	if err != nil && !dirscan.Absent(err) {
		return nil, entryrefusal.Folder(s.RootID, folder, err)
	}
	return dir, err
}

// scanCandidate decides about one enumerated entry. It lists a candidate, and
// one that it refuses, but neither a stray file nor a task retired after
// enumeration.
func (s *Store) scanCandidate(ctx context.Context, dir *os.File, folder, name string) (listed bool, err error) {
	listed, err = s.checkPrivateDirectoryEntry(dir, folder, name)
	err = s.classifyScanCandidate(ctx, folder, name, err)
	if prooferr.DecisionIs(err, taskretirement.ErrTaskPruned) {
		return false, nil
	}
	return listed || err != nil, err
}

// checkPrivateDirectoryEntry is the one rule for an entry of the open folder
// dir, whose entries are named by identities:
//   - an identity that opens as a private directory is listed;
//   - a regular file with any other name is another program's and is skipped:
//     Delegate keeps only directories there, so it cannot be hidden work;
//   - everything else might be hidden work and is refused by name.
//
// It follows no link, and it reads neither the entry nor its records.
func (s *Store) checkPrivateDirectoryEntry(dir *os.File, folder, name string) (listed bool, err error) {
	entry := entryrefusal.Entry{RootID: s.RootID, Folder: folder, Kind: entryKind(folder), Name: name}
	stray, err := strayfile.BesideIdentities(dir, name)
	if err != nil {
		return false, entry.Unreadable(err)
	}
	if stray {
		return false, nil
	}
	if err = recordid.ValidateTaskID(name); err != nil {
		return false, entry.Unexpected(err)
	}
	candidate, err := privatefile.OpenDirectoryAt(dir, name, filepath.Join(s.Root, folder, name))
	if err != nil {
		return false, entry.Unopened(err)
	}
	return true, candidate.Close()
}

// TaskIDs lists the sorted identities of existing task directories through
// the pinned root. Each name is only a read-only candidate, never release
// authority: the task's own records remain authoritative, and a partially
// created directory without its locks or records is still listed. It reads no
// task record and creates no directory, file or lock; an absent tasks parent
// lists nothing. A regular file whose name is not an identity is skipped; any
// other entry that is not a private directory named by a canonical identity,
// including a symlink, refuses the whole listing.
func (s *Store) TaskIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, tasksDirectory)
}

// WorkspaceOperationIDs lists the sorted identities of existing workspace
// operation directories through the pinned root. Each name is only a
// candidate index: the operation's own request record remains authoritative,
// and a directory whose request is not yet committed is still listed. An
// absent operations parent lists nothing and creates nothing. Entries are
// skipped and refused as in TaskIDs.
func (s *Store) WorkspaceOperationIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, workspacepath.OperationsDirectory)
}

// WorkspaceResourceIDs lists sorted physical candidates, including orphan and
// partial directories. It creates nothing and reads no inventory/request/state
// records. Workspace policy compares these candidates with its committed
// inventory; neither directory presence nor absence proves closure or custody.
// Entries are skipped and refused as in TaskIDs.
func (s *Store) WorkspaceResourceIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, workspacesDirectory)
}

// InspectionOperationIDs lists sorted candidates from the pinned root, including
// partial directories and orphan requests. It neither reads operation records
// nor creates storage. Operation records remain the sole closure authority.
// A missing parent lists nothing. Entries are skipped and refused as in TaskIDs,
// so a listing never hides possible active work.
func (s *Store) InspectionOperationIDs(ctx context.Context) ([]string, error) {
	return s.privateDirectoryIDs(ctx, inspectionsDirectory)
}

// CheckListingsContext runs the listings that supervisor maintenance and
// upgrades need, and returns the first refusal. It creates nothing and does
// not wait for another command that holds the state root.
func (s *Store) CheckListingsContext(ctx context.Context) error {
	return s.WithExistingReadObservation(ctx, func(ctx context.Context) error {
		for _, folder := range []string{tasksDirectory, inspectionsDirectory, workspacepath.OperationsDirectory, workspacesDirectory} {
			if _, err := s.scanPrivateDirectoryIDs(ctx, folder); err != nil {
				return err
			}
		}
		return nil
	})
}

// CheckListingsContext is Store.CheckListingsContext for a passive reader.
func (r *ReadOnlyStore) CheckListingsContext(ctx context.Context) error {
	return r.withBorrowedConnectorStoreContext(ctx, func(s *Store) error { return s.CheckListingsContext(ctx) })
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
