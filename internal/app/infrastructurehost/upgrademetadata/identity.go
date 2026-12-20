package upgrademetadata

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Open(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest) (store *taskdir.Store, pin taskdir.RootPin, resultErr error) {
	if err := errors.Join(operation.Validate(), request.Validate()); err != nil {
		return nil, pin, err
	}
	inputs := operation.Intent().Inputs
	if err := request.Context.ValidateContext(selected, inputs.Root, inputs.RootID); err != nil {
		return nil, pin, err
	}
	if request.Action == infraupgrade.UpgradeStatus {
		return nil, pin, infraprotocol.ErrOwnerRequest
	}
	store, resultErr = taskdir.OpenExistingStoreMetadataContext(ctx, inputs.Root, predicate.Default())
	if resultErr != nil {
		return nil, pin, resultErr
	}
	pin, resultErr = store.PinRootContext(ctx)
	if resultErr == nil && (pin.RootID() != inputs.RootID || pin.Device() != inputs.RootDevice || pin.Inode() != inputs.RootInode) {
		resultErr = infraorigin.ErrIdentity
	}
	if resultErr != nil {
		return nil, pin, errors.Join(resultErr, store.Close())
	}
	return store, pin, nil
}
