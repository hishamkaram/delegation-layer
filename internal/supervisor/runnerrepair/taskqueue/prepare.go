package taskqueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Prepare(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, taskID string) (_ queueprotocol.RunnerCommandReplacement, eligible bool, resultErr error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, taskfault.ErrIdentityMismatch
	}
	td, err := store.OpenTask(taskID)
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	return queuedRunnerCommandReplacementContext(ctx, store, supervisor, job, taskID, td)
}
