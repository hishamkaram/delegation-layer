package lease

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func WithMaintenanceLease(ctx context.Context, store *taskdir.Store, inspect func(context.Context) error) error {
	if ctx == nil || store == nil {
		return task.ErrInvalidPermit
	}
	if pueue.RequireRuntimeRestartBootstrap(ctx, store.Root) == nil {
		return inspect(ctx)
	}
	return pueue.WithSupervisorLeaseContext(ctx, store.Root, inspect)
}
