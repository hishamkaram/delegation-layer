package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/cancelview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
)

func cancel(a Arguments, deps Dependencies) commandResult {
	return cancelContext(context.Background(), a, deps)
}

func cancelContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.connectorOutput }()
	response := controlresponse.New("cancel")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	store, err := openStoreContext(ctx, root, deps.storeDependencies(), false)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { closeObservationStore(&result, store) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return failed(response, tasktarget.LocalError(ctx, store, a.TaskID, "cancel", err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	contextGuard, guardErr := connectorrequest.Borrow(ctx, a.Values, a.connectorOrigin, store, td)
	if guardErr != nil {
		return commandOutcome(connectorfailure.Result(response, guardErr))
	}
	if contextGuard != nil {
		defer func() {
			mergeCommandClose(&result, func() error { return contextGuard.Validate(ctx) })
		}()
	}

	response.RootID, response.TaskID = store.RootID, a.TaskID
	observed, err := cancelcmd.CancelWithRequestIDContext(ctx, root, td, a.remoteCancelID, deps.supervisorControlScope(), deps.supervisorLookup(), deps.supervisorControlClientOpener())
	err = tasktarget.Classify(ctx, store, a.TaskID, err)
	return commandOutcome(cancelview.Result(response, observed, err))
}
