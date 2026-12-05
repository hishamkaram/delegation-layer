package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func connectorDevicePath(a Arguments) *task.DevicePathConstraint {
	if a.NativeAccess.DevicePath {
		return &task.DevicePathConstraint{Version: 1}
	}
	return nil
}

func retainSelectedConnectorContext(ctx context.Context, a Arguments, store *taskdir.Store) (*taskdir.ConnectorContextLease, error) {
	if a.NativeAccess.DevicePath {
		return store.RetainDevicePathConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	}
	return store.RetainWorkspaceConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, connectorWorkspace(a.Connector))
}

func prepareDeviceModels(ctx context.Context, a *Arguments, root string, deps Dependencies) (resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	observed, err := reader.InspectDevicePathConnectorContext(ctx, a.Cwd)
	if err != nil {
		return err
	}
	if observed.RootToken != a.Models.ExpectedRoot {
		return task.ErrIdentityMismatch
	}
	binding, err := reader.RequireDevicePathConnectorContext(ctx, a.Models.ExpectedRoot, observed.ProjectToken)
	if err != nil {
		return err
	}
	a.Cwd, a.Models.binding = binding.Project.Path, binding.Clone()
	return nil
}
