package containment

import (
	"context"
	"fmt"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type lifetimeUnregisteredScope interface {
	EmptyContext(context.Context, []launchidentity.LaunchRef) (bool, error)
	DestroyEmpty() error
}

func DisposeUnregistered(ctx context.Context, scope lifetimeUnregisteredScope, assurance lifetimebackend.Assurance) error {
	if scope == nil {
		return task.ErrEvidenceFault
	}
	if assurance == lifetimebackend.AssuranceCooperative {
		// Commit order guarantees that an intent without registration never
		// authorized a worker launch. Dispose the prepared scope directly; an
		// ownerless cooperative Empty call cannot prove a terminal state.
		return scope.DestroyEmpty()
	}
	empty, err := scope.EmptyContext(ctx, nil)
	if err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("%w: unregistered planned scope is populated", scopeerr.ErrNotEmpty)
	}
	return scope.DestroyEmpty()
}
