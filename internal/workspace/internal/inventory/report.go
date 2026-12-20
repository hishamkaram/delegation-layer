package inventory

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// reportRegistry runs a listing of the root inventory as a report.
func reportRegistry(ctx context.Context, registry *taskdir.ControlDir, fn func(*taskdir.ControlTransaction) error) error {
	return registry.ReadWithLock(ctx, taskdir.ObserveControlReads, fn)
}
