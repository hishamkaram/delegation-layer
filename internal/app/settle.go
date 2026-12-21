package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionsettlement"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementbootstrap"
	"github.com/hishamkaram/delegation-layer/internal/app/tasksettlement"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func settle(a Arguments, deps Dependencies) commandResult {
	return settleContext(context.Background(), a, deps)
}

func settleContext(parent context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := controlresponse.New("settle")
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	options := supervisorControlOptions(deps)
	ctx, cancel := supervisortimeout.ControlContextWithParent(parent, options)
	defer cancel()
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { closeObservationStore(&result, store) }()
	if a.SettlementKind == "inspection" {
		response.RootID = store.RootID
		return settleInspectionContext(ctx, a, store, response, deps)
	}
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return failed(response, tasktarget.LocalError(ctx, store, a.TaskID, "settle", err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	err = settlementbootstrap.With(ctx, store, func(locked context.Context) error {
		var actionErr error
		response.Settlement, actionErr = taskSettlement(deps).Locked(locked, a.Values, store, td)
		return actionErr
	})
	if err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response}
}

func settleInspectionContext(ctx context.Context, a Arguments, store *taskdir.Store, response controlresponse.Envelope, deps Dependencies) commandResult {
	runtime := inspectionsettlement.Runtime{Options: func() pueue.Options { return supervisorControlOptions(deps) }, Lookup: deps.supervisorLookup}
	return commandOutcome(runtime.Settle(ctx, a.Values, store, response))
}

func supervisorMaintenanceCommand(a Arguments, deps Dependencies) commandResult {
	if a.Command == "settle" {
		return settle(a, deps)
	}
	return supervisorCommand(a, deps)
}

func taskSettlement(deps Dependencies) tasksettlement.Runtime {
	return tasksettlement.Runtime{Options: func() pueue.Options { return supervisorControlOptions(deps) }, Lookup: deps.supervisorLookup}
}
