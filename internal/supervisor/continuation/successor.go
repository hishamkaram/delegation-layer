package continuation

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func PrepareContinuationSuccessor(ctx context.Context, root string, successor supervisorref.SupervisorRef, options supervisorconfig.ContinuationOptions) (supervisorref.SupervisorRef, error) {
	if !supervisorroot.IsPrivateConfig(root, successor.ConfigPath) {
		return successor, nil
	}
	ready := successor
	err := pueue.WithBootstrapLockContext(ctx, root, func(lockedContext context.Context) error {
		current, err := RevalidateContinuationSuccessor(lockedContext, root, successor, options.OpenStore)
		if err != nil {
			return err
		}
		successor = current
		ready = current
		legacyBinding, present, err := recoveryalias.Read(root)
		if err != nil {
			return err
		}
		if !present {
			return nil
		}
		// The alias is the immediate predecessor for the current successor. The
		// continuation's saved task may point to an older generation after a
		// second migration, so it must not be used to validate this cleanup.
		if supervisorref.SameSupervisorIdentity(legacyBinding, successor) {
			return nil
		}
		clientExecutable, daemonExecutable, err := installation.ResolvePrivateSupervisorExecutables(options.Lookup())
		if err != nil {
			return err
		}
		currentClient, err := pueue.PreparePrivateWithLock(lockedContext, clientExecutable, daemonExecutable, root, options.Options)
		if err != nil {
			return err
		}
		if !supervisorref.SameSupervisorIdentity(currentClient.Binding(), successor) {
			return prooferr.Classify(queueprotocol.ErrBinding, currentClient.Close())
		}
		startErr := currentClient.StartPrivate(lockedContext, root)
		closeErr := currentClient.CloseAfterPending(startErr)
		if startErr != nil {
			return errors.Join(startErr, closeErr)
		}
		if closeErr != nil {
			return closeErr
		}
		ready = currentClient.Binding()
		return pueue.RetirePrivateRecoveryBindingWithOptionsContext(lockedContext, root, ready, options.Options)
	})
	return ready, err
}

func RevalidateContinuationSuccessor(ctx context.Context, root string, candidate supervisorref.SupervisorRef, openStore supervisorconfig.StoreOpener) (supervisorref.SupervisorRef, error) {
	store, err := openStore(ctx, root)
	if task.RecordAbsent(err) {
		return candidate, nil
	}
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	// The answer selects the supervisor a continuation is submitted to, so a
	// migrated head is proven before it is followed.
	resolution, resolutionErr := supervisorgeneration.ProveGenerationWithLock(ctx, store, candidate)
	if resolutionErr == nil && resolution.PrivateAuthority {
		resolutionErr = supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, store, resolution)
	}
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
	if resolution.GroupPresent && !supervisorref.SameSupervisorIdentity(resolution.Active, candidate) {
		return supervisorref.SupervisorRef{}, taskfault.ErrIdentityMismatch
	}
	return candidate, nil
}
