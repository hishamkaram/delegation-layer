package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/interactioncommand"
)

func interactionCommand(a Arguments, deps storeDependencies) commandResult {
	return interactionCommandContext(context.Background(), a, deps)
}

func interactionCommandContext(ctx context.Context, a Arguments, deps storeDependencies) commandResult {
	result := commandOutcome(interactioncommand.Run(ctx, a.Values, a.connectorOrigin, deps.openContext))
	result.connectorOutput = a.connectorOutput
	return result
}
