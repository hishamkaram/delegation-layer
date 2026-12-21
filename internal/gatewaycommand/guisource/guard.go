package guisource

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Guard(ctx context.Context, registry predicate.Registry, root, expected string) (resultErr error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	observed, err := store.RootTokenContext(ctx)
	if err != nil || observed != expected {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return nil
}

func FromLocal(local deviceclient.LocalContextInfo) guiupgrade.Source {
	return guiupgrade.Source{Executable: local.DelegateExecutable, Root: local.DelegateRoot, Context: local.DelegateRootContext}
}
