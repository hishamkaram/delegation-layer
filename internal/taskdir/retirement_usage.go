package taskdir

import (
	"context"
	"io/fs"
	"path"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// TaskLogicalBytesContext sums the apparent sizes of the regular files in one
// task directory. It follows no symlink and creates nothing. The total is a
// logical size, never the space a filesystem would free.
func (s *Store) TaskLogicalBytesContext(ctx context.Context, id string) (int64, error) {
	return s.logicalBytesContext(ctx, id, path.Join("tasks", id))
}

// RetiredTaskLogicalBytesContext sums a retired directory still awaiting
// reclamation in retention trash.
func (s *Store) RetiredTaskLogicalBytesContext(ctx context.Context, id string) (int64, error) {
	return s.logicalBytesContext(ctx, id, path.Join(retentionDirectoryName, retentionTrashName, id))
}

func (s *Store) logicalBytesContext(ctx context.Context, id, directory string) (int64, error) {
	if ctx == nil {
		return 0, context.Canceled
	}
	if err := task.ValidateTaskID(id); err != nil {
		return 0, err
	}
	var total int64
	err := fs.WalkDir(s.rootHandle.FS(), directory, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// PendingRetirementReclamationContext counts entries in retention trash. It
// creates nothing; an absent trash directory counts nothing.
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
	if err := validateControlName(name); err != nil {
		return false, err
	}
	exists, err := s.entryExists(filepath.Join(s.Root, "workspace-registry", name))
	if directoryAbsent(err) {
		return false, nil
	}
	return exists, err
}
