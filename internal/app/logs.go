package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/logcommand"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
)

func logs(a Arguments, deps storeDependencies) (result commandResult) {
	return logsContext(context.Background(), a, deps)
}

func logsContext(ctx context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	response := controlresponse.New("logs")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	store, err := openStoreContext(ctx, root, deps, false)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return failed(response, tasktarget.LocalError(ctx, store, a.TaskID, "logs", err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	return commandOutcome(logcommand.Read(ctx, response, store, td))
}
