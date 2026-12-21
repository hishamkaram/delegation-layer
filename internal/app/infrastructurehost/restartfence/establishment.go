package restartfence

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Validate(ctx context.Context, target *taskdir.Store, initial infrastartup.InitialOperation) error {
	if ctx == nil || target == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := initial.Validate(target.RootID); err != nil {
		return err
	}
	pending, err := restartview.Pending(ctx, target.Root)
	if err != nil {
		return err
	}
	if !pending {
		if initial.Kind == infrastartup.InitialRuntimeRestart {
			return infraprotocol.ErrOwnerIncompatible
		}
		return nil
	}
	if initial.Kind != infrastartup.InitialRuntimeRestart {
		return restartstate.ErrPrivateRuntimeRestartPending
	}
	return validatePendingRuntimeReference(ctx, target, initial.RestartFrom)
}

func validatePendingRuntimeReference(ctx context.Context, target *taskdir.Store, from infrastartup.StartupReference) (resultErr error) {
	reference := infrarestart.RuntimeRestartReference{RootID: target.RootID, Startup: from}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, target.Root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	if err = restarthistory.ValidateRuntimeRestartReference(ctx, reader, reference); err != nil {
		return err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(reference)
	if err != nil {
		return err
	}
	observed, err := restartview.Observe(ctx, target.Root, restartstate.RuntimeRestartReference(token))
	if err != nil {
		return err
	}
	if observed.Phase == restartstate.RuntimeRestartReady {
		return infraprotocol.ErrOwnerBusy
	}
	if observed.Phase == restartstate.RuntimeRestartSuccessorAccepted && !observed.SuccessorBirthRecorded {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_birth_unknown", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending, queueprotocol.ErrUnknown)}
	}
	return ctx.Err()
}
