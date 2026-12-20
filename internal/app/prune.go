package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/prunecommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func productionPruneEnvironment(deps Dependencies) prunecommand.Environment {
	return prunecommand.New(func() pueue.Options { return supervisorControlOptions(deps) }, deps.supervisorLookup)
}

func tasksCommandContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	env := productionPruneEnvironment(deps)
	return commandOutcome(env.Run(ctx, a.Root, a.pruneAge, a.PruneApply, func() predicate.Registry { return deps.storeDependencies().registry() }))
}
