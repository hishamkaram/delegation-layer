package app

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/statusview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"

	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"

	"github.com/hishamkaram/delegation-layer/internal/app/activityview"
	"github.com/hishamkaram/delegation-layer/internal/app/assurance"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
)

func status(a Arguments, deps Dependencies) commandResult {
	return statusContext(context.Background(), a, deps)
}

func statusContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := controlresponse.New("status")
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
		targetErr := tasktarget.LocalError(ctx, store, a.TaskID, "status", err)
		if prooferr.DecisionIs(targetErr, taskretirement.ErrTaskPruned) {
			return commandOutcome(statusview.Pruned(ctx, store, a.TaskID, targetErr))
		}
		return failed(response, targetErr, 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	// Runs before td.Close. Only the caller's interruption changes the result.
	defer func() {
		if a.Connector.ExpectedRoot == "" && !storecustody.Retained(result.err, store) {
			result.response.Activity = activityview.Observe(ctx, root, a.TaskID, deps.storeDependencies().registry(), deps.remoteRootPin, deps.ReportDiagnostic)
			observeContinuedBy(ctx, store, td, deps.remoteRootPin, deps.ReportDiagnostic, &result)
			maintenancewake.Report(ctx, maintenancewake.NewObserver(root, deps.supervisorControlScope(), deps.supervisorLookup(), nil), td, deps.ReportDiagnostic)
		}
	}()
	defer func() { fillRecordedTaskContextForOperation(ctx, store, td, deps.Environment, &result) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	activity, activityErr := td.ReadOutputActivityContext(ctx)
	if activityErr != nil {
		return failed(response, activityErr, 1)
	}
	if activity != nil {
		response.LastProviderOutputAt = activity.LastProviderOutputAt
		response.ProviderOutputActivity = activity
	}
	observed, err := taskstatus.StatusContext(ctx, store, td, observationSupervisorOptions(deps.supervisorControlScope(), deps.supervisorLookup(), deps.infrastructureRouting()), deps.RunnerExecutable, deps.storeDependencies().providerCatalog())
	if err = tasktarget.Classify(ctx, store, a.TaskID, err); prooferr.DecisionIs(err, taskretirement.ErrTaskPruned) {
		return commandOutcome(statusview.Pruned(ctx, store, a.TaskID, err))
	}
	maintenancewake.ReportDeferral(deps.ReportDiagnostic, observed.MaintenanceError)
	taskview.Apply(&response, observed.Observation, root)
	if a.Connector.IncludeExecutionAssurance {
		evidence, readErr := lifetimeread.LoadEvidence(ctx, td)
		if readErr != nil {
			return failed(response, errors.Join(err, readErr), 1)
		}
		response.ExecutionAssurance, readErr = assurance.Describe(evidence)
		if readErr != nil {
			return failed(response, errors.Join(err, readErr), 1)
		}
	}
	if observed.ControlObservation {
		return commandOutcome(statusview.Observation(response, err))
	}
	if err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response, code: 0}
}
