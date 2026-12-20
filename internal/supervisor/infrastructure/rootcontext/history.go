package rootcontext

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// FindHistoricalRootContext finds a saved token's exact native preimage in this
// root's validated startup history. It neither adopts that history as the live
// process generation nor proves that no other copy of the root exists.
func FindHistoricalRootContext(ctx context.Context, store *taskdir.ReadOnlyStore, expectedToken string) (coordinates taskrootbinding.RootContextCoordinates, found bool, resultErr error) {
	if err := taskdigest.ValidateSHA256(expectedToken); err != nil {
		return coordinates, false, err
	}
	resultErr = startupread.WithPassiveRecords(ctx, store, func(reader startupread.OwnerReader, pin taskdir.RootPin) error {
		var err error
		coordinates, found, err = startupread.FindOrigin(ctx, reader, pin, expectedToken)
		return err
	})
	if resultErr != nil {
		return taskrootbinding.RootContextCoordinates{}, false, resultErr
	}
	return coordinates, found, nil
}

// ProveHistoricalRootContext verifies the first repair's exact origin in the
// existing journal. Its immutable startup records need no current boot or
// instance lease. Release this short transaction before taking maintenance EX.
func ProveHistoricalRootContext(ctx context.Context, store *taskdir.Store, expected taskdir.RootPin, origin taskrootbinding.RootContextCoordinates) (bool, error) {
	token, err := taskrootbinding.ConnectorRootToken(expected.RootID(), origin)
	if err != nil {
		return false, err
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return false, err
	}
	if !pin.Equal(expected) {
		return false, taskfault.ErrIdentityMismatch
	}
	journal, err := store.TryOpenInfrastructureContext(ctx)
	if err != nil {
		return false, err
	}
	return taskdir.ControlValue(func(read func(*taskdir.ControlTransaction) error) error {
		if err := journal.CloseWithError(journal.TryWithLock(ctx, read)); err != nil {
			return err
		}
		current, err := store.PinRootContext(ctx)
		if err != nil {
			return err
		}
		if !current.Equal(pin) {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}, func(tx *taskdir.ControlTransaction) (bool, error) {
		got, found, err := startupread.FindOrigin(ctx, transactionread.Borrow(tx), pin, token)
		if err != nil {
			return false, err
		}
		if !found || got != origin {
			// The refusal may rest entirely on the journal listing.
			return false, tx.Prove()
		}
		return true, nil
	})
}
