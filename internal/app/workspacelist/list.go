package workspacelist

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceview"

	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func Run(parent context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope) (result controlresponse.Envelope, exitCode int, resultErr error) {
	if a.WorkspaceLimit == 0 {
		a.WorkspaceLimit = commandinput.DefaultWorkspacePageSize
	}
	if a.WorkspaceLimit < 1 || a.WorkspaceLimit > commandinput.DefaultWorkspacePageSize {
		return commandfailure.Result(response, task.ErrInvalidPermit, 2)
	}
	ctx, cancel := context.WithTimeout(parent, workspace.DefaultBudget)
	defer cancel()
	ids, err := workspaceresource.ResourceIDs(ctx, store)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	for _, id := range ids {
		if id <= a.WorkspaceAfter {
			continue
		}
		if len(response.Workspaces) == a.WorkspaceLimit {
			response.WorkspaceCursor = response.Workspaces[len(response.Workspaces)-1].ID
			break
		}
		// A listing reports each workspace; it proves none of their records.
		resource, loadErr := workspaceresource.LoadResourceReport(ctx, store, id)
		if loadErr != nil {
			return commandfailure.Result(response, loadErr, 1)
		}
		description, describeErr := workspacedescription.Describe(ctx, resource)
		closeErr := resource.Close()
		if err = errors.Join(describeErr, closeErr); err != nil {
			return commandfailure.Result(response, err, 1)
		}
		response.Workspaces = append(response.Workspaces, workspaceview.ListSummary(description))
	}
	return response, 0, nil
}
