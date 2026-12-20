package hostoptions

import (
	"context"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (c Callbacks) RuntimeRestartAuthorizer(store *taskdir.Store) func(context.Context, string, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef, []queuestatus.Job) error {
	if c.RuntimeRestartAuthorization == nil {
		return nil
	}
	return func(ctx context.Context, root string, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		if store == nil || root != store.Root {
			return infraorigin.ErrIdentity
		}
		return c.RuntimeRestartAuthorization(ctx, store, from, binding, jobs)
	}
}
