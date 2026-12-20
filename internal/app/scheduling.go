package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduledefinition"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulemutation"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// openContext retains the invocation's root pin and predicate authority.
func (deps storeDependencies) openContext(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
	return openStoreContext(ctx, root, deps, create)
}

func scheduleCommand(a Arguments, deps storeDependencies) commandResult {
	switch {
	case a.ScheduleAction == "create":
		return commandOutcome(scheduledefinition.Create(a.Values, a.teamTarget, deps.openContext))
	case schedulelookup.IsQuery(a.Values):
		return commandOutcome(schedulequery.Run(context.Background(), a.Values, deps.registry))
	default:
		return commandOutcome(schedulemutation.Execute(a.Values, deps.openContext))
	}
}
