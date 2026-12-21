package modelscope

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"

	"github.com/hishamkaram/delegation-layer/internal/predicate"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Open(ctx context.Context, root string, binding *taskconnector.ConnectorContext, registry predicate.Registry, pinExpected *taskdir.RootPin) (*taskdir.Store, *taskdir.PathProjectCustody, error) {
	// The expected root is checked before any filesystem support probe writes.
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
	if err != nil {
		return nil, nil, err
	}
	custody, err := store.NewPathProjectCustody(ctx, *binding)
	if err == nil {
		err = storeaccess.Check(ctx, store, pinExpected)
	}
	if err == nil {
		err = store.ProbeFilesystemSupportContext(ctx)
	}
	if err != nil {
		return nil, nil, errors.Join(err, store.Close())
	}
	return store, custody, nil
}
