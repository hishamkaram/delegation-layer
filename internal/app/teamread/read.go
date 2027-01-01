package teamread

import (
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"

	"github.com/hishamkaram/delegation-layer/internal/task"

	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func Read(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, source func(context.Context) teamcatalog.Source, stdin io.Reader, view *nativeread.Response) error {
	a := commandinput.Values{Command: "teams", Cwd: input.Cwd, ProjectRoot: input.ProjectRoot, TeamID: input.TeamID, TeamScope: input.Scope, TeamAfter: input.Cursor, TeamLimit: input.Limit}
	switch operation {
	case taskread.Teams:
		a.TeamAction = "list"
	case taskread.Team:
		a.TeamAction = "show"
	case taskread.TeamDefault:
		a.TeamAction, a.TeamDefaultAction = "default", "show"
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return taskread.Failure(taskread.InvalidRequest, "teams", errors.New("unsupported Team read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "teams", errors.New("unsupported Team read"))
	}
	value, err := teamcommand.Execute(ctx, a, source(ctx), stdin)
	if err != nil {
		return readFailure(err)
	}
	switch operation {
	case taskread.Teams:
		view.Teams, view.TeamCursor = &value, value.NextCursor
	case taskread.Team:
		view.Team = &value
	case taskread.TeamDefault:
		view.TeamDefault = &value
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return task.ErrInvariantFault
	}
	return nil
}

// readFailure gives the Team owner's text to a failure whose code names no
// cause. A code that does, such as a reached time limit, keeps its own.
func readFailure(err error) *taskread.Error {
	failure := taskread.Classify("teams", err)
	if failure.Code == taskread.ObservationFailed {
		failure.Message = teamfailure.Explain(err)
	}
	return failure
}
