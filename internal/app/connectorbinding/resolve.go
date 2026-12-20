package connectorbinding

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func Resolve(ctx context.Context, a commandinput.Values, registry func() predicate.Registry) (string, *taskconnector.ConnectorContext, error) {
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return "", nil, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return "", nil, err
	}
	var binding *taskconnector.ConnectorContext
	var readErr error
	if a.NativeAccess.DevicePath {
		binding, readErr = reader.RequireDevicePathConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	} else {
		binding, readErr = reader.RequireWorkspaceConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Connector.Workspace())
	}
	if err = errors.Join(readErr, reader.Close()); err != nil {
		return "", nil, err
	}
	requestedProject, projectErr := projectdir.Observe(ctx, a.Cwd)
	if projectErr != nil {
		return "", nil, projectErr
	}
	if !binding.Project.MatchesObservation(requestedProject) {
		return "", nil, taskfault.ErrIdentityMismatch
	}
	return root, binding, nil
}
