package launchselection

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Target(ctx context.Context, reader *taskdir.ReadOnlyStore, request ownerframe.OwnerRequest) (taskdir.RootPin, infralaunch.LaunchContext, error) {
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return pin, infralaunch.LaunchContext{}, err
	}
	if pin.Root() != request.Target.Root || pin.RootID() != request.Target.RootID {
		return pin, infralaunch.LaunchContext{}, infraorigin.ErrIdentity
	}
	selected, err := contextread.Passive(ctx, reader, request.Context)
	if err != nil {
		return pin, infralaunch.LaunchContext{}, err
	}
	if err = Validate(selected, request.Context, pin); err != nil {
		return pin, infralaunch.LaunchContext{}, err
	}
	return pin, selected.Clone(), nil
}
