package workspacecommand

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacelist"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	workspacerelease "github.com/hishamkaram/delegation-layer/internal/workspaces/release"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	workspaceverification "github.com/hishamkaram/delegation-layer/internal/workspaces/verification"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func Execute(parent context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope, optionsForCommand func() workspacesubmission.OperationOptions) (result controlresponse.Envelope, exitCode int, resultErr error) {
	resources := workspaceuse.Own(store)
	defer func() {
		result, exitCode, resultErr = AfterClose(result, exitCode, resultErr, a, resources.CloseAfter(resultErr))
	}()
	response.RootID = store.RootID
	if a.WorkspaceAction == "list" {
		return workspacelist.Run(parent, a, store, response)
	}
	budget, err := workspacedispatch.ParseBudget(a.WorkspaceBudget)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	observationBudget := workspacewatch.Budget(a.WorkspaceAction, a.Watch, budget)
	ctx, cancel := context.WithTimeout(parent, observationBudget)
	defer cancel()
	options := optionsForCommand()
	resource, err := resources.Load(ctx, a.WorkspaceID)
	if err != nil {
		return commandfailure.Result(response, targetabsence.Workspace(ctx, store, a.WorkspaceID, err), 1)
	}
	if a.WorkspaceBudget == "" {
		budget = time.Duration(resource.Request().BudgetNanos)
	}
	if a.WorkspaceAction != "status" {
		if err = options.ValidateGitEnvironment(); err != nil {
			return commandfailure.Result(response, err, 2)
		}
	}
	busy, err := resources.TryAcquire(ctx)
	if busy {
		return ActionResponse(ctx, store, resource, a.WorkspaceAction, a.Discard, workspaceacknowledgement.RequestedAction(a.WorkspaceOperationID), response, workspace.ErrBusy)
	}
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	ack, actionErr := Action(ctx, a, store, resource, options, budget)
	return ActionResponse(ctx, store, resource, a.WorkspaceAction, a.Discard, ack, response, actionErr)
}

func Action(ctx context.Context, a commandinput.Values, store *taskdir.Store, resource *workspaceresource.Resource, options workspacesubmission.OperationOptions, budget time.Duration) (workspaceacknowledgement.ActionAcknowledgement, error) {
	switch a.WorkspaceAction {
	case "status":
		return workspaceacknowledgement.RequestedAction(a.WorkspaceOperationID), workspacewatch.Watch(ctx, store, resource, options, a.WorkspaceOperationID, a.Watch)
	case "exec":
		return workspaceverification.BeginVerification(ctx, store, resource, options, a.ExecArguments, budget)
	case "release":
		return workspacerelease.BeginRelease(ctx, store, resource, options, a.Discard, budget)
	case "forget":
		return workspaceforget.BeginForget(ctx, store, resource, options, budget)
	default:
		return workspaceacknowledgement.ActionAcknowledgement{}, task.ErrInvalidPermit
	}
}
