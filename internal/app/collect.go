package app

import (
	"context"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/collectionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"

	"github.com/hishamkaram/delegation-layer/internal/app/providersession"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
)

func collectContext(ctx context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.connectorOutput }()
	response := controlresponse.New("collect")
	if a.Connector.ExpectedRoot != "" {
		deps.observeSupervisor = false
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	store, err := openStoreContext(ctx, root, deps, false)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { closeObservationStore(&result, store) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return failed(response, tasktarget.LocalError(ctx, store, a.TaskID, "collect", err), 1)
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

	// Runs before td.Close. Only the caller's interruption changes the result.
	defer func() {
		if a.Connector.ExpectedRoot == "" && !storecustody.Retained(result.err, store) {
			observeContinuedBy(ctx, store, td, deps.remoteRootPin, deps.reportDiagnostic, &result)
			maintenancewake.Report(ctx, maintenancewake.NewObserver(root, deps.supervisorOptions, deps.supervisorLookup, result.err), td, deps.reportDiagnostic)
		}
	}()
	defer func() { fillRecordedTaskContextForOperation(ctx, store, td, deps.environment, &result) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	observed, err := collection.CollectContext(ctx, root, td, deps.collectionOptions(a.Watch))
	err = tasktarget.Classify(ctx, store, a.TaskID, err)
	taskview.Apply(&response, observed.Observation, root)
	response.Raw = observed.Raw
	if observed.Completion != nil {
		return commandOutcome(collectionview.Completed(response, observed.Completion, root, err, providersession.Status(ctx, td, observed.Completion.Outcome)))
	}
	return commandOutcome(collectionview.Pending(response, observed, err))
}

// collectCommand also says what the task is doing when the collection ends
// before the result: a caller that waits must see when nobody works on the task.
// The Gateway gets the same answer as before.
func collectCommand(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	result := collectContext(ctx, a, deps.storeDependencies())
	if result.code != 3 || result.err != nil || a.Connector.ExpectedRoot != "" {
		return result
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(result.response, err, 1)
	}
	result.response.Activity = observeActivity(ctx, root, result.response.RootID, a.TaskID, deps)
	return result
}

func (deps storeDependencies) collectionOptions(watch time.Duration) collection.CollectionOptions {
	var reported sync.Once
	return collection.CollectionOptions{
		Watch: watch, ObserveSupervisor: deps.observeSupervisor,
		Supervisor: observationSupervisorOptions(deps.supervisorOptions, deps.supervisorLookup, deps.infrastructureRouting()),
		Catalog:    deps.providerCatalog(), Registry: deps.registry,
		ReportMaintenanceDeferral: func(err error) {
			if err != nil {
				reported.Do(func() { maintenancewake.ReportDeferral(deps.reportDiagnostic, err) })
			}
		},
	}
}
