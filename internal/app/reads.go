package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/guardedtask"

	"github.com/hishamkaram/delegation-layer/internal/app/catalogread"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	"github.com/hishamkaram/delegation-layer/internal/app/taskreadcommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
)

func runNativeReadContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	if a.Command == "task-read" {
		return taskReadCommandContext(ctx, a, deps)
	}
	return nativeReadCommandContext(ctx, a, deps)
}

func nativeReadCommandContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	runtime := catalogread.Runtime{Input: deps.Input, Registry: func() predicate.Registry { return deps.storeDependencies().registry() }, TeamSource: deps.teamSource}
	return commandOutcome(runtime.Read(ctx, a.Values))
}

func taskReadCommandContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	result := commandOutcome(deps.taskReader().Read(ctx, a.Values))
	// Only a Gateway calls task-read, and it rejects fields it does not know.
	result.connectorOutput = connectorview.Legacy
	return result
}

func (deps Dependencies) taskReader() taskreadcommand.Runtime {
	return taskreadcommand.Runtime{Input: deps.Input, Registry: func() predicate.Registry { return deps.storeDependencies().registry() }, Catalog: deps.Catalog, Environment: deps.Environment, Queue: func(root string) currentqueue.NativeCurrentQueue {
		lookup := deps.supervisorLookup()
		return currentqueue.NativeCurrentQueue{Root: root, Options: deps.supervisorControlScope(), SelectPair: func(context.Context) (string, string, error) {
			return installation.ResolvePrivateSupervisorExecutables(lookup)
		}}
	}}
}

func classifyGuardedTaskFailure(a Arguments, result *commandResult) {
	if !guardedtask.Typed(a.Values, result.err) {
		return
	}
	policy := result.connectorOutput
	*result = commandOutcome(nativeview.Failure(result.response, result.err))
	result.connectorOutput = policy
}
