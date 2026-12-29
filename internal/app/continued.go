package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// observeContinuedBy adds the tasks that continued td for a caller on this host.
// An SSH request pins the root it opened, and its reply omits the field. A
// failed lookup never changes the command result; the caller's own interruption
// does.
func observeContinuedBy(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, sshRoot *taskdir.RootPin, report func(error), result *commandResult) {
	if sshRoot != nil {
		return
	}
	continued, err := successorview.Observe(ctx, store, td, report)
	if err != nil {
		mergeCommandClose(result, func() error { return err })
		return
	}
	result.response.ContinuedBy = continued
}
