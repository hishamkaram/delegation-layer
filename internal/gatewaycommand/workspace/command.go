package workspace

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/workspaceread"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
)

func Run(ctx context.Context, c selectedprofile.Profile, args input.Arguments, response gatewayreply.Response) (gatewayreply.Response, error) {
	switch args.WorkspaceAction {
	case "list":
		values, err := c.Client.ListWorkspaces(ctx, c.Directory)
		response.Workspaces = &values
		return response, err
	case "allow":
		return allowWorkspace(ctx, c, args, response)
	case "update":
		update := deviceclient.WorkspaceUpdate{Alias: args.Alias}
		value, err := c.Client.UpdateWorkspace(ctx, c.Directory, args.WorkspaceID, args.ExpectedRevision, update)
		response.Workspace = &value
		return response, err
	case "remove":
		value, err := c.Client.RemoveWorkspace(ctx, c.Directory, args.WorkspaceID, args.ExpectedRevision)
		response.Workspace = &value
		return response, err
	default:
		return response, errors.New("unsupported_gateway_workspace_action")
	}
}

func allowWorkspace(ctx context.Context, c selectedprofile.Profile, args input.Arguments, response gatewayreply.Response) (gatewayreply.Response, error) {
	local, err := c.Inspect(ctx)
	if err != nil {
		return response, err
	}
	directory, token, err := workspaceread.Inspect(ctx, local.DelegateRoot, local.DelegateRootContext, args.Directory, c.Predicates)
	if err != nil {
		return response, err
	}
	alias := args.Alias
	if alias == "" {
		alias = filepath.Base(directory)
	}
	if err = taskorigin.ValidateConnectorID(alias); err != nil {
		return response, errors.New("workspace requires a valid explicit --alias")
	}
	approval := deviceclient.WorkspaceApproval{Alias: alias, Directory: directory, NativeContext: token}
	value, err := c.Client.AllowWorkspace(ctx, c.Directory, approval)
	response.Workspace = &value
	return response, err
}
