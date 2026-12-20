package restartauthority

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"
	supervisorquiescence "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The host owns store and its cleanup. Control lends the actual bootstrap EX
// and complete queue snapshot; only its journal may enable the fenced scan.
// Infrastructure separately owns current-startup and native process authority.
func Authorize(ctx context.Context, store *taskdir.Store, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	if ctx == nil || store == nil {
		return os.ErrInvalid
	}
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, store.Root); err != nil {
		return err
	}
	if err := validateRuntimeRestartSubject(ctx, store, from); err != nil {
		return err
	}
	return supervisorquiescence.CheckRuntimeRestartQuiescence(ctx, store, from, binding, jobs)
}

func validateRuntimeRestartSubject(ctx context.Context, store *taskdir.Store, from restartstate.RuntimeRestartReference) (resultErr error) {
	reference, err := infrarestart.ParseRuntimeRestartReference(string(from))
	if err != nil {
		return err
	}
	if reference.RootID != store.RootID {
		return taskfault.ErrIdentityMismatch
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	return restarthistory.ValidateRuntimeRestartReference(ctx, reader, reference)
}
