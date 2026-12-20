package restarthistory

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ValidateRuntimeRestartReference reads only the named immutable startup. A
// newer head cannot change its subject or turn a stale reference into a restart.
func ValidateRuntimeRestartReference(ctx context.Context, reader *taskdir.ReadOnlyStore, reference infrarestart.RuntimeRestartReference) error {
	if ctx == nil || reader == nil {
		return os.ErrInvalid
	}
	if err := reference.Validate(); err != nil {
		return err
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if pin.RootID() != reference.RootID {
		return infraorigin.ErrIdentity
	}
	intent, err := startupread.Passive(reader).ReadIntent(ctx, recordpath.IntentName(reference.Startup.Sequence))
	if err != nil {
		return err
	}
	if err = rootidentity.ValidateHistoricalIntent(intent, pin); err != nil {
		return err
	}
	if intent.Inputs.RootDevice != pin.Device() || intent.Inputs.RootInode != pin.Inode() {
		return infraorigin.ErrIdentity
	}
	if err = reference.Startup.ValidateIntent(intent); err != nil {
		return err
	}
	after, err := reader.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(after) {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

// ReadRuntimeRestartSuccessorContext validates the named historical successor's
// immutable purpose and context. It grants no live native or Start authority.
func ReadRuntimeRestartSuccessorContext(ctx context.Context, reader *taskdir.ReadOnlyStore, from, successor infrarestart.RuntimeRestartReference) (infralaunch.LaunchContextReference, error) {
	if from.RootID != successor.RootID || successor.Startup.Sequence <= from.Startup.Sequence {
		return infralaunch.LaunchContextReference{}, infraorigin.ErrIdentity
	}
	if err := ValidateRuntimeRestartReference(ctx, reader, from); err != nil {
		return infralaunch.LaunchContextReference{}, err
	}
	if err := ValidateRuntimeRestartReference(ctx, reader, successor); err != nil {
		return infralaunch.LaunchContextReference{}, err
	}
	intent, err := startupread.Passive(reader).ReadIntent(ctx, recordpath.IntentName(successor.Startup.Sequence))
	if err != nil {
		return infralaunch.LaunchContextReference{}, err
	}
	if err = successor.Startup.ValidateIntent(intent); err != nil {
		return infralaunch.LaunchContextReference{}, err
	}
	if intent.Inputs.Initial.Kind != infrastartup.InitialRuntimeRestart || intent.Inputs.Initial.RestartFrom != from.Startup {
		return infralaunch.LaunchContextReference{}, infraorigin.ErrIdentity
	}
	return intent.Inputs.Context, nil
}
