package startupread

import (
	"context"
	"os"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Passive history reads use current namespace pins, but never probe boot or
// process presence, acquire an instance lease, or reinterpret old native pins.
func WithPassiveRecords(ctx context.Context, store *taskdir.ReadOnlyStore, callback func(OwnerReader, taskdir.RootPin) error) error {
	if store == nil {
		return os.ErrInvalid
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if err = callback(passiveOwnerReader{passiveIntentReader{store}}, pin); err != nil {
		return err
	}
	current, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(current) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func PassiveAssumption(ctx context.Context, store *taskdir.ReadOnlyStore, reference infrastartup.StartupReference) (record infrastartup.StartupAssumption, resultErr error) {
	resultErr = WithPassiveRecords(ctx, store, func(reader OwnerReader, pin taskdir.RootPin) error {
		var err error
		record, err = Assumption(ctx, reader, pin, reference)
		return err
	})
	return record, resultErr
}

func PassivePublication(ctx context.Context, store *taskdir.ReadOnlyStore, reference infrastartup.StartupReference) (record infrastartup.OwnerPublication, resultErr error) {
	resultErr = WithPassiveRecords(ctx, store, func(reader OwnerReader, pin taskdir.RootPin) error {
		var err error
		record, err = Publication(ctx, reader, pin, reference)
		return err
	})
	return record, resultErr
}
