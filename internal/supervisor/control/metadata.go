package control

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReadTaskMetadataSupervisor reads the immutable predecessor metadata through
// its canonical validating reader. The locator selects data, never authority;
// the actual Store and its unchanged root pin own the read boundary.
func ReadTaskMetadataSupervisor(ctx context.Context, store *taskdir.Store, source infrabinding.SavedBindingSource) (binding supervisorref.SupervisorRef, resultErr error) {
	if ctx == nil || store == nil {
		return binding, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return binding, err
	}
	if source.Kind != infrabinding.SavedBindingTaskMetadata {
		return binding, infraorigin.ErrIdentity
	}
	if err := source.Validate(); err != nil {
		return binding, err
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return binding, err
	}
	if source.RootID != pin.RootID() {
		return binding, infraorigin.ErrIdentity
	}
	td, err := store.OpenTask(source.OwnerID)
	if err != nil {
		return binding, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	_, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		return binding, err
	}
	binding = meta.SupervisorConfig
	if err = source.ValidateBinding(binding); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if !supervisorroot.IsPrivateConfig(pin.Root(), binding.ConfigPath) {
		return supervisorref.SupervisorRef{}, infraorigin.ErrIdentity
	}
	if err = CheckInfrastructureTarget(ctx, store, pin); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	return binding, nil
}
