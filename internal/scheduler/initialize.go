package scheduler

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func OpenOrInitialize(ctx context.Context, root *taskdir.Store) (contract.Store, error) {
	opened, err := storage.Open(ctx, root)
	if err == nil || !pathstate.OnlyMissing(err) {
		return opened, err
	}
	lease, err := AcquireOwnerLease(ctx, root)
	if err != nil {
		return nil, err
	}
	opened, err = storage.Open(ctx, root)
	switch {
	case err == nil:
		err = opened.Close()
	case pathstate.OnlyMissing(err):
		err = lease.Migrate(ctx)
	}
	if err = errors.Join(err, lease.Close()); err != nil {
		return nil, err
	}
	return storage.Open(ctx, root)
}
