package taskdir

import (
	"context"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/accounting"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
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
	return s.logicalBytesContext(ctx, id, retentionpath.Logical(id))
}

func (s *Store) logicalBytesContext(ctx context.Context, id, directory string) (int64, error) {
	if ctx == nil {
		return 0, context.Canceled
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return 0, err
	}
	return accounting.LogicalBytes(ctx, s.rootHandle.FS(), directory)
}
