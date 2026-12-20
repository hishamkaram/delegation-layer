package scheduledispatch

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

// Bind takes an independent copy of the committed definition. Private
// invocation bindings remain with the application.
func Bind(arguments *commandinput.Values, root string, request schedulerruntime.DispatchRequest) (*taskteam.TeamTarget, policy.BudgetIntent) {
	definition := request.Definition.Clone()
	arguments.Root, arguments.TaskID = root, request.TaskID
	arguments.Provider, arguments.Auto = definition.Request.Provider, definition.Request.Auto
	arguments.Config, arguments.Cwd = definition.Request.Config, definition.Request.CanonicalCwd
	arguments.Brief, arguments.BriefBytes = "", definition.Brief
	budget := policy.ExplicitBudget
	if definition.Request.Config.Budget == "" {
		budget = policy.LegacyScheduleBudget
	}
	return definition.Request.Team, budget
}
