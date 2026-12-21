package teamselection

import (
	"context"
	"errors"
	"fmt"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamreplay"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func Resolve(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, id, cwd string) (dispatchrequest.DispatchRequest, error) {
	if request.TeamTarget == nil {
		if request.ExpectedTeamSelection != nil {
			return request, teamcontract.ErrTeamSelectionChanged
		}
		return request, taskteam.ValidateTeamContext(request.TeamContext)
	}
	if request.ResumeTask != "" {
		return request, fmt.Errorf("%w: continuation inherits its recorded Team selection", taskteam.ErrInvalidTeamSelection)
	}
	old, exists, err := teamreplay.Recorded(store, id, request)
	if err != nil {
		return request, err
	}
	if exists {
		request.Provider, request.Auto, request.Config = old.Provider, false, old.RequestedConfig
		request.TeamContext, request.TeamTarget = old.Team.Clone(), nil
		return request, nil
	}
	if options.Members == nil {
		return request, fmt.Errorf("%w: Member resolver unavailable", taskteam.ErrInvalidTeamSelection)
	}
	ctx, cancel := context.WithTimeout(ctx, workspace.DefaultBudget)
	defer cancel()
	source, err := teamSourceCwd(ctx, store, request, cwd)
	if err != nil {
		return request, err
	}
	member, err := options.Members(ctx, request.TeamTarget.Clone(), store.Root, source, request.ProjectRoot)
	if err != nil {
		return request, err
	}
	intent := taskteam.TeamIntent{Provider: request.Provider, Auto: request.Auto, Config: request.Config}
	selected, err := teamcontract.Select(member, intent)
	if err != nil {
		return request, err
	}
	if request.ExpectedTeamSelection != nil && !request.ExpectedTeamSelection.Equal(selected) {
		return request, teamcontract.ErrTeamSelectionChanged
	}
	request.Provider, request.Auto, request.Config = selected.Execution.Provider, selected.Execution.Auto, selected.Execution.Config
	request.TeamContext = selected.Context
	return request, nil
}

func teamSourceCwd(ctx context.Context, store *taskdir.Store, request dispatchrequest.DispatchRequest, cwd string) (source string, resultErr error) {
	if request.WorkspaceID == "" {
		return cwd, nil
	}
	resource, err := workspaceresource.LoadResource(ctx, store, request.WorkspaceID)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	return resource.Request().SourceCwd, nil
}
