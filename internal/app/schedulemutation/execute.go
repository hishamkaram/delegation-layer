package schedulemutation

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulepolicy"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulestate"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Execute(a commandinput.Values, open func(context.Context, string, bool) (*taskdir.Store, error)) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("schedule")
	if err := schedulelookup.Validate(a); err != nil {
		return commandfailure.Result(response, err, 2)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), schedulecommand.OperationTimeout)
	defer cancel()
	store, err := open(ctx, root, false)
	if err != nil {
		if schedulelookup.MissingRoot(root, err) {
			return schedulelookup.MissingResult(a, response)
		}
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
	}()
	response.RootID = store.RootID
	schedules, err := schedulestorage.Open(ctx, store)
	if err != nil {
		if pathstate.OnlyMissing(err) {
			return schedulelookup.MissingResult(a, response)
		}
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, schedules.Close())
	}()
	return executeStored(ctx, schedules, a, response)
}

func executeStored(ctx context.Context, schedules contract.Store, a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	switch a.ScheduleAction {
	case "list":
		return schedulequery.List(ctx, schedules, a, response)
	case "show":
		return schedulequery.Show(ctx, schedules, a.ScheduleID, response)
	case "policy":
		return schedulepolicy.Execute(ctx, schedules, a, response)
	case "pause", "resume", "delete":
		return schedulestate.Change(ctx, schedules, a, response, time.Now().UTC())
	default:
		return commandfailure.Result(response, errors.New("unknown schedule action"), 2)
	}
}
