package nativecli

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (f *Fixture) RememberServingOwner(ctx context.Context) (resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	if reader.RootID() != f.rootID {
		return taskfault.ErrIdentityMismatch
	}
	startup, _, err := observeRuntimeRestartCLICleanupOwner(ctx, reader)
	if err != nil {
		return err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: f.rootID, Startup: startup})
	if err != nil {
		return err
	}
	return f.rememberStartup(token)
}
