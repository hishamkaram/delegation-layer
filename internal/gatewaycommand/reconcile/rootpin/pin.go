package rootpin

import (
	"context"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Require(ctx context.Context, store *taskdir.Store, expected taskdir.RootPin) error {
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(expected) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
