package scheduleread

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"

	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func Read(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, view *nativeread.Response) (resultErr error) {
	a := commandinput.Values{Command: "schedule", Root: root, ScheduleID: input.ID, ScheduleLimit: input.Limit, ScheduleAfter: input.Cursor}
	switch operation {
	case taskread.Schedules:
		a.ScheduleAction = "list"
	case taskread.Schedule:
		a.ScheduleAction = "show"
	case taskread.ScheduleHealth:
		a.ScheduleAction = "health"
	case taskread.SchedulePolicy:
		a.ScheduleAction, a.SchedulePolicyOperation = "policy", "get"
	case taskread.ScheduleHistory:
		a.ScheduleAction, a.ScheduleBefore = "history", input.Cursor
	case taskread.ScheduleExecution:
		a.ScheduleAction, a.TaskID = "execution", input.ID
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Teams, taskread.Team, taskread.TeamDefault:
		return taskread.Failure(taskread.InvalidRequest, "schedule", errors.New("unsupported schedule read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "schedule", errors.New("unsupported schedule read"))
	}
	store, err := schedulestorage.OpenReadOnly(ctx, reader)
	if err != nil {
		return openFailure(err)
	}
	defer func() { resultErr = queryFailure(resultErr, store.Close()) }()
	r, _, queryErr := schedulequery.Execute(ctx, store, reader, a, controlresponse.New("schedule"))
	if queryErr != nil {
		return queryErr
	}
	view.Schedules, view.Schedule, view.ScheduleCursor = r.Schedules, r.Schedule, r.ScheduleCursor
	view.ScheduleHealth, view.SchedulePolicy, view.ScheduleHistory, view.ScheduleExecution = r.ScheduleHealth, r.SchedulePolicy, r.ScheduleHistory, r.ScheduleExecution
	return nil
}
