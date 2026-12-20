package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/teamselection"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerhost"
	"github.com/hishamkaram/delegation-layer/internal/app/teamschedule"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func (d Dependencies) teamSource(ctx context.Context) teamcatalog.Source {
	d = d.withCapturedEnvironmentContext(ctx)
	return teamcatalog.Source{Path: d.TeamCatalogPath, Environment: d.Environment, Providers: d.Catalog}
}

func scheduleCommandWithTeams(a Arguments, deps Dependencies) (result commandResult) {
	if a.ScheduleAction == "create" || a.ScheduleAction == "resume" {
		if err := schedulerhost.Check(a.Root, func() predicate.Registry { return deps.storeDependencies().registry() }); err != nil {
			return failed(controlresponse.New("schedule"), err, schedulerhost.ResultCode(err))
		}
		defer func() {
			result = commandOutcome(schedulerhost.Finish(a.Root, func() predicate.Registry { return deps.storeDependencies().registry() }, result.response, result.code, result.err))
		}()
	}
	if a.ScheduleAction == "create" && teamselection.Resolve(a.Values, a.teamTarget) != nil {
		return createTeamScheduleCommand(a, deps)
	}
	return scheduleCommand(a, deps.storeDependencies())
}

func createTeamScheduleCommand(a Arguments, deps Dependencies) commandResult {
	return commandOutcome(teamschedule.Create(a.Values, deps.teamSource, func() *taskteam.TeamTarget { return teamselection.Resolve(a.Values, a.teamTarget) }, func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
		return deps.storeDependencies().openContext(ctx, root, create)
	}))
}
