package teamschedule

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduledefinition"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleinput"

	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"

	"github.com/hishamkaram/delegation-layer/internal/config"
	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Only requested choices and the catalog identity are saved. Member defaults
// are validated here, then resolved anew for each definitely new occurrence.
func Create(a commandinput.Values, source func(context.Context) teamcatalog.Source, requested func() *taskteam.TeamTarget, open func(context.Context, string, bool) (*taskdir.Store, error)) (controlresponse.Envelope, int, error) {
	response := controlresponse.New("schedule")
	if err := scheduleinput.ValidateShape(a); err != nil {
		return commandfailure.Result(response, err, 2)
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	root, cwd, err := config.ValidateDirectories(root, a.Cwd)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), schedulecommand.OperationTimeout)
	defer cancel()
	member, err := source(ctx).Lookup(ctx, *requested(), root, cwd, a.ProjectRoot)
	if err != nil {
		return commandfailure.Result(response, err, teamfailure.ExitCode(err))
	}
	if _, err = teamcontract.MergeExecution(member.Member.ExecutionDefaults, taskteam.TeamIntent{Provider: a.Provider, Auto: a.Auto, Config: a.Config}); err != nil {
		return commandfailure.Result(response, err, 2)
	}
	target := taskteam.TeamTarget{Team: member.Record.Reference.Clone(), MemberID: member.Member.ID, CatalogID: member.CatalogID}
	return scheduledefinition.Create(a, &target, open)
}
