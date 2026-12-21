package dispatchrequest

import (
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

func WorkspaceDispatchRequest(request DispatchRequest) workspacedispatch.DispatchRequest {
	result := workspacedispatch.DispatchRequest{
		Isolation: request.Isolation, WorkspaceID: request.WorkspaceID, Base: request.Base,
		Provider: request.Provider, Auto: request.Auto, Config: request.Config,
		WorkspaceBudget: request.WorkspaceBudget, Cwd: request.Cwd,
		HasWorkspaceBinding: request.WorkspaceBinding != nil, RunnerOwnership: supervisorselection.RequestedRunnerOwnership(request.Selection),
	}
	if request.TeamContext != nil {
		// Keep workspace identity about requested intent, not mutable defaults.
		target, intent := request.TeamContext.Target.Clone(), request.TeamContext.Intent
		result.Team, result.TeamIntent = &target, &intent
	}
	return result
}
