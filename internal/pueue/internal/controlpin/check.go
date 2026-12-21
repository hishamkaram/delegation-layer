package controlpin

import (
	"context"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Check(ctx context.Context, root taskdir.RootPin) error {
	if ctx == nil {
		return context.Canceled
	}
	actual, err := Read(ctx, root.Root())
	if err != nil {
		return err
	}
	if !actual.Equal(root) {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}
