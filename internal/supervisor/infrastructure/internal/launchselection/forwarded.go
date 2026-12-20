package launchselection

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Forwarded(ctx context.Context, target *taskdir.Store, reference infralaunch.LaunchContextReference) (selected infralaunch.LaunchContext, resultErr error) {
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, pin.Root(), predicate.Default())
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	selected, err = contextread.Passive(ctx, reader, reference)
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	if err = reference.ValidateContext(selected, pin.Root(), pin.RootID()); err != nil {
		return infralaunch.LaunchContext{}, err
	}
	return selected, nil
}
