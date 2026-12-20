package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/checkpointcommand"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// checkpointCommand parses nothing and decides no lifecycle policy: the
// workspaces owner admits, schedules, qualifies, removes and lists, and this
// command projects its acknowledgement and qualified descriptions.
func checkpointCommand(a Arguments, deps Dependencies) commandResult {
	return checkpointCommandContext(context.Background(), a, deps)
}

func checkpointCommandContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	deps = deps.withCapturedEnvironmentContext(ctx)
	return runCheckpointCommandContext(ctx, a, deps.storeDependencies(), workspaceRuntimeOptions(deps))
}

func runCheckpointCommandContext(ctx context.Context, a Arguments, deps storeDependencies, options workspacesubmission.OperationOptions) commandResult {
	out := checkpointcommand.Run(ctx, a.Values, func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
		return openStoreContext(ctx, root, deps, create)
	}, options)
	return commandResult{response: out.Response, code: out.Code, err: out.Err}
}
