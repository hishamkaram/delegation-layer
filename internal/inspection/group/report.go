package group

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// reportGroupRecords runs a read of a group journal as a report. The group
// chain is always read this way: a caller that acts on what the walk found
// proves the exact records it relies on in a transaction of its own.
func reportGroupRecords(ctx context.Context, control *taskdir.ControlDir, fn func(*taskdir.ControlTransaction) error) error {
	return control.ReadWithLock(ctx, taskdir.ObserveControlReads, fn)
}
