package modelscope

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Resolve(ctx context.Context, a commandinput.Values, root string, registry func() predicate.Registry) (binding *taskconnector.ConnectorContext, resultErr error) {
	if a.NativeAccess.DevicePath {
		return device(ctx, a, root, registry)
	}
	if !a.Models.Requested() {
		return nil, nil
	}
	data, err := controlinput.ReadToken(ctx, a.Models.WorkspaceFile)
	if err != nil {
		return nil, err
	}
	constraint := &taskconnector.WorkspaceConstraint{Token: string(data), RelativeProject: a.Models.RelativePath}
	if err = constraint.Validate(); err != nil {
		return nil, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	observation, err := reader.InspectWorkspaceConnectorContext(ctx, constraint)
	if err != nil {
		return nil, err
	}
	if observation.RootToken != a.Models.ExpectedRoot {
		return nil, taskfault.ErrIdentityMismatch
	}
	binding, err = reader.RequireWorkspaceConnectorContext(ctx, a.Models.ExpectedRoot, observation.ProjectToken, constraint)
	if err != nil {
		return nil, err
	}
	if !binding.Project.IsPath() || (a.Cwd != "" && a.Cwd != binding.Project.Path) {
		return nil, taskfault.ErrIdentityMismatch
	}
	return binding.Clone(), nil
}

func device(ctx context.Context, a commandinput.Values, root string, registry func() predicate.Registry) (binding *taskconnector.ConnectorContext, resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	observed, err := reader.InspectDevicePathConnectorContext(ctx, a.Cwd)
	if err != nil {
		return nil, err
	}
	if observed.RootToken != a.Models.ExpectedRoot {
		return nil, taskfault.ErrIdentityMismatch
	}
	binding, err = reader.RequireDevicePathConnectorContext(ctx, a.Models.ExpectedRoot, observed.ProjectToken)
	if err != nil {
		return nil, err
	}
	return binding.Clone(), nil
}
