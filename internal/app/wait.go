package app

import (
	"context"
	"errors"
	"os"
	"time"

	waitargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/wait"
	waitfailure "github.com/hishamkaram/delegation-layer/internal/app/taskwait/failure"
	waitpoll "github.com/hishamkaram/delegation-layer/internal/app/taskwait/watch"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func waitTasks(a Arguments, deps storeDependencies) (result commandResult) {
	return waitTasksContext(context.Background(), a, deps)
}

func waitTasksContext(parent context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	response := controlresponse.New("wait")
	if err := waitargs.Validate(a.Values); err != nil {
		return failed(response, err, 2)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	duration := a.Watch
	if duration == 0 {
		duration = 5 * time.Second // One passive sample still has a finite I/O bound.
	}
	ctx, cancel := context.WithTimeout(parent, duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.registry())
	if err != nil {
		if a.Watch > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return commandResult{response: response, code: 3}
		}
		if _, statErr := os.Stat(root); errors.Is(statErr, os.ErrNotExist) {
			return commandOutcome(waitfailure.Project(response, "task_not_found", err))
		}
		return commandOutcome(waitfailure.Project(response, "task_observation_failed", err))
	}
	defer func() { mergeCommandClose(&result, reader.Close) }()
	response.RootID = reader.RootID()
	return commandOutcome(waitpoll.Run(ctx, a.Values, reader, response, time.Second))
}
