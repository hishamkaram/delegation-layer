package pinnedstores

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Access supplies real durable stores at the command owner's narrow port.
// Native app tests separately exercise the canonical frontend opener and pin.
type Access struct {
	WriteFault, ReadFault taskdir.FaultInjector
}

func (a Access) Open(ctx context.Context, root string, create bool, pin *taskdir.RootPin) (*taskdir.Store, error) {
	var store *taskdir.Store
	var err error
	if create && pin == nil {
		store, err = taskdir.InitStoreWithPredicatesContext(ctx, root, predicate.Default())
	} else {
		store, err = taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
	}
	if err != nil {
		return nil, err
	}
	if pin != nil {
		actual, pinErr := store.PinRootContext(ctx)
		if pinErr == nil && !actual.Equal(*pin) {
			pinErr = remoteprotocol.ErrIdentity
		}
		if pinErr != nil {
			return nil, errors.Join(pinErr, store.Close())
		}
	}
	if a.WriteFault != nil {
		store.SetFaultInjector(a.WriteFault)
	}
	return store, nil
}

func (a Access) Read(ctx context.Context, root string, pin *taskdir.RootPin) (*taskdir.ReadOnlyStore, error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicate.Default())
	if err != nil {
		return nil, err
	}
	if pin != nil {
		actual, pinErr := reader.PinRootContext(ctx)
		if pinErr == nil && !actual.Equal(*pin) {
			pinErr = remoteprotocol.ErrIdentity
		}
		if pinErr != nil {
			return nil, errors.Join(pinErr, reader.Close())
		}
	}
	if a.ReadFault != nil {
		reader.SetFaultInjector(a.ReadFault)
	}
	return reader, nil
}
