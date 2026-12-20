package scheduledefinition

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleinput"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/grammar"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/lookup"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/timezone"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Create(a commandinput.Values, team *taskteam.TeamTarget, open func(context.Context, string, bool) (*taskdir.Store, error)) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("schedule")
	input, err := scheduleinput.Prepare(a, team, time.Now, randomid.NewTaskID)
	if err != nil {
		code := 1
		if errors.Is(err, schedulecommand.ErrInvalidInput) {
			code = 2
		}
		return commandfailure.Result(response, err, code)
	}
	response.Schedule = &scheduleview.Response{ID: input.ID}
	definition, warnings, err := schedulecommand.BuildDefinition(input)
	if err != nil {
		code := 1
		if !errors.Is(err, lookup.ErrLookup) && !errors.Is(err, recurrence.ErrRangeExhausted) && (errors.Is(err, grammar.ErrInvalidExpression) || errors.Is(err, timezone.ErrInvalidTimezone) || errors.Is(err, timezone.ErrLocalTimezone) || errors.Is(err, schedulecommand.ErrInvalidInput)) {
			code = 2
		}
		return commandfailure.Result(response, err, code)
	}
	for _, warning := range warnings {
		response.ScheduleWarnings = append(response.ScheduleWarnings, scheduleview.Warning{Code: warning.Code, Message: warning.Message})
	}
	response.Schedule.State = contract.StateEnabled
	if err = responsejson.Write(io.Discard, response); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), schedulecommand.OperationTimeout)
	defer cancel()
	root, err := open(ctx, input.Root, true)
	if err != nil {
		response.Schedule.State = ""
		return commandfailure.Result(response, err, 1)
	}
	defer func() { result, exitCode, resultErr = afterClose(result, exitCode, resultErr, root.Close()) }()
	response.RootID = root.RootID
	store, err := scheduler.OpenOrInitialize(ctx, root)
	if err != nil {
		response.Schedule.State = ""
		return commandfailure.Result(response, err, 1)
	}
	defer func() { result, exitCode, resultErr = afterClose(result, exitCode, resultErr, store.Close()) }()
	if err = responsejson.Write(io.Discard, response); err != nil {
		response.Schedule.State = ""
		return commandfailure.Result(response, err, 1)
	}
	return commit(ctx, store, definition, response)
}

func commit(ctx context.Context, store contract.Store, definition contract.Definition, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	match, err := schedulecommand.Create(ctx, store, definition)
	if err != nil {
		response.Schedule.State = ""
		response.Schedule.NextAction = "inspect_schedule"
		response.Schedule.DefinitionMatched = match
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, nil
}

func afterClose(result controlresponse.Envelope, code int, prior, closeErr error) (controlresponse.Envelope, int, error) {
	result, code, prior = commandfailure.AfterClose(result, code, prior, closeErr)
	if code == 1 && result.Schedule != nil && (result.Schedule.State == contract.StateEnabled || result.Schedule.NextAction == "inspect_schedule") {
		result.Schedule.NextAction = "inspect_schedule"
	}
	return result, code, prior
}
