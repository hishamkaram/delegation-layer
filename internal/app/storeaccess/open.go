package storeaccess

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Open(ctx context.Context, root string, registry func() predicate.Registry, expected *taskdir.RootPin, create bool) (*taskdir.Store, error) {
	if expected != nil {
		create = false
	}
	var store *taskdir.Store
	var err error
	if create {
		store, err = taskdir.InitStoreWithPredicatesContext(ctx, root, registry())
	} else {
		store, err = taskdir.OpenStoreWithPredicatesContext(ctx, root, registry())
	}
	if err != nil {
		return nil, err
	}

	if pinErr := Check(ctx, store, expected); pinErr != nil {
		return nil, errors.Join(pinErr, store.Close())
	}
	return store, nil
}

func ReadRemote(ctx context.Context, root string, registry predicate.Registry, expected *taskdir.RootPin) (*taskdir.ReadOnlyStore, error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil {
		return nil, err
	}

	if pinErr := verify(ctx, reader, expected, remoteprotocol.ErrIdentity); pinErr != nil {
		return nil, errors.Join(pinErr, reader.Close())
	}
	return reader, nil
}

// ReadAgain opens the root for a second look at a task that the caller already
// read there. It refuses another root that has taken the same path since, so
// one answer never mixes two roots. A pin already names the root.
func ReadAgain(ctx context.Context, root, rootID string, registry predicate.Registry, expected *taskdir.RootPin) (*taskdir.ReadOnlyStore, error) {
	reader, err := ReadRemote(ctx, root, registry, expected)
	if err != nil {
		return nil, err
	}
	if expected == nil && reader.RootID() != rootID {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, reader.Close())
	}
	return reader, nil
}

type rootObserver interface {
	PinRootContext(context.Context) (taskdir.RootPin, error)
}

func Check(ctx context.Context, store *taskdir.Store, expected *taskdir.RootPin) error {
	return verify(ctx, store, expected, taskfault.ErrIdentityMismatch)
}

func verify(ctx context.Context, observer rootObserver, expected *taskdir.RootPin, mismatch error) error {
	if expected == nil {
		return nil
	}
	pin, err := observer.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(*expected) {
		return mismatch
	}
	return nil
}
