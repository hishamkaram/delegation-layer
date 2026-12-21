package continuation

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func RebindContinuation(ctx context.Context, root string, saved supervisorref.SupervisorRef, options supervisorconfig.ContinuationOptions) (supervisorref.SupervisorRef, error) {
	if ctx == nil {
		return supervisorref.SupervisorRef{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	// The task's supervisor reference is durable evidence. Keep it unchanged;
	// newSupervisorClient reopens the private endpoint through the current
	// state-root pair and adopts a compatible daemon without rewriting task or
	// inspection history. Explicit supervisor repair owns real migrations.
	if !supervisorroot.IsPrivateConfig(root, saved.ConfigPath) {
		return saved, nil
	}
	if err := supervisorref.ValidateFreshSupervisorRef(saved); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	return rebindPrivateContinuation(ctx, root, saved, options)
}

func rebindPrivateContinuation(ctx context.Context, root string, saved supervisorref.SupervisorRef, options supervisorconfig.ContinuationOptions) (supervisorref.SupervisorRef, error) {
	store, err := options.OpenStore(ctx, root)
	if task.RecordAbsent(err) {
		return saved, nil
	}
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	resolution, resolutionErr := supervisorgeneration.ResolveGeneration(ctx, store, saved)
	closeErr := store.Close()
	if resolutionErr != nil {
		return supervisorref.SupervisorRef{}, errors.Join(resolutionErr, closeErr)
	}
	if closeErr != nil {
		return supervisorref.SupervisorRef{}, closeErr
	}
	if resolution.PrivateAuthority || resolution.GroupMigrated {
		return resolution.Active, nil
	}
	if resolution.GroupPresent {
		return saved, nil
	}
	current, currentErr := resolveCurrentContinuationSupervisor(ctx, root, options)
	if currentErr != nil {
		return supervisorref.SupervisorRef{}, currentErr
	}
	return reconcilePrivateContinuationBinding(root, saved, current)
}

// reconcilePrivateContinuationBinding is the single no-journal continuation
// decision. The resolved endpoint and config path must remain the same as the
// predecessor; digest drift is accepted only when the state root has no
// conflicting persisted logical binding, allowing an installation upgrade to
// refresh stale task provenance without opening a second queue.
func reconcilePrivateContinuationBinding(root string, saved, current supervisorref.SupervisorRef) (supervisorref.SupervisorRef, error) {
	if saved.ConfigPath != current.ConfigPath || saved.Endpoint != current.Endpoint {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: continuation predecessor uses a changed private supervisor endpoint", queueprotocol.ErrPrivateSupervisorMigrationRequired)
	}
	drift, err := bindingrecord.LogicalDrift(root, current)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if drift {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: continuation predecessor uses a changed private supervisor binding", queueprotocol.ErrPrivateSupervisorMigrationRequired)
	}
	return current, nil
}

func resolveCurrentContinuationSupervisor(ctx context.Context, root string, options supervisorconfig.ContinuationOptions) (supervisorref.SupervisorRef, error) {
	clientExecutable, daemonExecutable, err := installation.ResolvePrivateSupervisorExecutables(options.Lookup())
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	client, err := pueue.PreparePrivate(ctx, clientExecutable, daemonExecutable, root, options.Options)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	binding := client.Binding()
	if err = client.CloseAfterPending(nil); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	return binding, nil
}
