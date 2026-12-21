package control

import (
	"context"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrepareContinuation derives the active generation from original predecessor
// metadata on every call. A passive, ready generation needs no owner contact;
// preparation and alias retirement belong exclusively to the resident.
func (r ControlRuntime) PrepareContinuation(ctx context.Context, store *taskdir.Store, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	if ctx == nil || store == nil {
		return nil, os.ErrInvalid
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	original, err := ReadTaskMetadataSupervisor(operation, store, source)
	if err != nil {
		return nil, err
	}
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return nil, err
	}
	client, err := r.probeContinuation(operation, store, pin, original)
	if err != nil || client != nil {
		return client, err
	}
	if r.Routing == nil {
		return nil, ErrInfrastructureAuthorityUnavailable
	}
	selected, err := r.captureLaunchContext(pin)
	if err != nil {
		return nil, err
	}
	disposition, err := r.Routing.PrepareContinuation(operation, store, selected, source)
	if err != nil {
		return nil, err
	}
	if err = disposition.Validate(); err != nil {
		return nil, err
	}
	if err = CheckInfrastructureTarget(operation, store, pin); err != nil {
		return nil, err
	}
	original, err = ReadTaskMetadataSupervisor(operation, store, source)
	if err != nil {
		return nil, err
	}
	client, err = r.probeContinuation(operation, store, pin, original)
	if err != nil || client != nil {
		return client, err
	}
	return nil, fmt.Errorf("%w: continuation reply has no verified ready successor", ErrInfrastructureAuthorityUnavailable)
}

func (r ControlRuntime) probeContinuation(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, original supervisorref.SupervisorRef) (client *pueue.Client, resultErr error) {
	entered := false
	resultErr = pueue.WithSupervisorLeaseContext(ctx, pin.Root(), func(locked context.Context) error {
		entered = true
		if err := CheckInfrastructureTarget(locked, store, pin); err != nil {
			return err
		}
		// The client this returns admits a continuation on the active
		// generation, so the head that selects it is proven.
		generation, err := supervisorgeneration.ProveGenerationWithLock(locked, store, original)
		if err != nil {
			return err
		}
		if (!generation.PrivateAuthority && !generation.GroupMigrated) || generation.GroupCleanupDue {
			return nil
		}
		alias, present, err := recoveryalias.Read(pin.Root())
		if err != nil {
			return err
		}
		if present && !supervisorref.SameSupervisorIdentity(alias, generation.Active) {
			return nil
		}
		client, err = r.probeSavedWith(locked, store, pin, generation.Active, pueue.ProbeSavedPrivateCompatible)
		return err
	})
	if !entered && prooferr.DecisionIs(resultErr, pueue.ErrPrivateSupervisorNotInitialized) {
		return nil, nil
	}
	return client, resultErr
}
