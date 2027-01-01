package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/recheckcommand"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func recheck(a Arguments, deps storeDependencies) (result commandResult) {
	response := controlresponse.New("recheck")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 2)
	}
	store, err := openStore(root, deps, false)
	if err != nil {
		code := 1
		if errors.Is(err, taskfault.ErrUnsupportedSchema) {
			code = 2
		}
		return failed(response, err, code)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		err = tasktarget.LocalError(context.Background(), store, a.TaskID, "recheck", err)
		code := 1
		if task.RecordAbsent(err) {
			code = 2
		}
		return failed(response, err, code)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	return commandOutcome(recheckcommand.Run(response, store, td, deps.registry()))
}
