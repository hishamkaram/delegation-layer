package teamproject

import (
	"context"
	"fmt"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func Validate(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, cwd string) error {
	if request.TeamTarget == nil || request.TeamContext == nil || request.TeamContext.Target.Team.Scope != "project" {
		return nil
	}
	if options.CheckTeamProject == nil {
		return fmt.Errorf("%w: project validator unavailable", taskteam.ErrInvalidTeamSelection)
	}
	ctx, cancel := context.WithTimeout(ctx, workspace.DefaultBudget)
	defer cancel()
	return options.CheckTeamProject(ctx, request.TeamContext.Target.Team, cwd, request.ProjectRoot)
}
