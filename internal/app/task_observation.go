package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/macsession"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

func status(a Arguments, deps Dependencies) commandResult {
	return statusContext(context.Background(), a, deps)
}

func statusContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := newResponse("status")
	root, err := tasklifecycle.ResolveRoot(a.Root)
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
		targetErr := localTaskTargetError(ctx, store, a.TaskID, "status", err)
		if errors.Is(targetErr, task.ErrTaskPruned) {
			return prunedStatusFailure(ctx, store, a.TaskID, targetErr)
		}
		return failed(response, targetErr, 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	// Runs before td.Close; it never changes the command result.
	defer func() {
		if a.Connector.ExpectedRoot == "" && !cleanupRetainsStore(result.err, store) {
			reportContextTaskMaintenance(ctx, taskMaintenanceObserver{root: root, options: deps.supervisorControlScope(), lookup: deps.supervisorLookup()}, td, deps.ReportDiagnostic)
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
	observed, err := tasklifecycle.StatusContext(ctx, store, td, observationSupervisorOptions(deps.supervisorControlScope(), deps.supervisorLookup(), deps.infrastructureRouting()), deps.RunnerExecutable, deps.storeDependencies().providerCatalog())
	if err = prunedTaskError(ctx, store, a.TaskID, err); errors.Is(err, task.ErrTaskPruned) {
		return prunedStatusFailure(ctx, store, a.TaskID, err)
	}
	reportTaskMaintenanceDeferral(deps.ReportDiagnostic, observed.MaintenanceError)
	applyTaskObservation(&response, observed.Observation, root)
	if a.Connector.IncludeExecutionAssurance {
		evidence, readErr := taskdir.LoadLifetimeEvidenceContext(ctx, td)
		if readErr != nil {
			return failed(response, errors.Join(err, readErr), 1)
		}
		response.ExecutionAssurance, readErr = describeExecutionAssurance(evidence)
		if readErr != nil {
			return failed(response, errors.Join(err, readErr), 1)
		}
	}
	if observed.ControlObservation {
		return statusObservationResult(response, err)
	}
	if err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response, code: 0}
}

func collect(a Arguments, deps storeDependencies) commandResult {
	return collectContext(context.Background(), a, deps)
}

func collectContext(ctx context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.Connector.outputPolicy }()
	response := newResponse("collect")
	if a.Connector.ExpectedRoot != "" {
		deps.observeSupervisor = false
	}
	root, err := tasklifecycle.ResolveRoot(a.Root)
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
		return failed(response, prunedTaskError(ctx, store, a.TaskID, err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	contextGuard, guardErr := retainOpenedTaskGuardContext(ctx, a, store, td)
	if guardErr != nil {
		return connectorFailure(response, guardErr)
	}
	if contextGuard != nil {
		defer func() {
			mergeCommandClose(&result, func() error { return contextGuard.Validate(ctx) })
		}()
	}

	// Runs before td.Close; it never changes the command result.
	defer func() {
		if a.Connector.ExpectedRoot == "" && !cleanupRetainsStore(result.err, store) {
			reportContextTaskMaintenance(ctx, taskMaintenanceObserver{root: root, options: deps.supervisorOptions, lookup: deps.supervisorLookup}, td, deps.reportDiagnostic)
		}
	}()
	defer func() { fillRecordedTaskContextForOperation(ctx, store, td, deps.environment, &result) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	observed, err := tasklifecycle.CollectContext(ctx, root, td, deps.collectionOptions(a.Watch))
	err = prunedTaskError(ctx, store, a.TaskID, err)
	applyTaskObservation(&response, observed.Observation, root)
	response.Raw = observed.Raw
	if observed.Completion != nil {
		return completedCollectionResponse(response, observed.Completion, root, err, recordedProviderSessionStatus(ctx, td, observed.Completion.Outcome))
	}
	if err != nil {
		return failed(response, err, 1)
	}
	if observed.OperatorDisposition != nil {
		return failed(response, errors.New("task has a maintenance-only administrative settlement; native execution remains unknown"), 1)
	}
	if observed.Interrupted() {
		return failed(response, errTaskInterrupted, 1)
	}
	if observed.Waiting {
		return commandResult{response: response, code: 3}
	}
	return commandResult{response: response, code: 0}
}

// errTaskInterrupted is collect's operational failure for a turn whose native
// lifetime closed without a seal or outcome. Status reports the same
// observation successfully because observing it is not a failure.
var errTaskInterrupted = errors.New("task was interrupted before it published an outcome")

func reportTaskMaintenanceDeferral(report func(error), err error) {
	if err != nil {
		reportObservationDiagnostic(report, fmt.Errorf("delegation-layer: task supervisor maintenance deferred: %w", err))
	}
}

func reportObservationDiagnostic(report func(error), err error) {
	if report != nil {
		report(err)
		return
	}
	log.Printf("%v", err)
}

func (deps storeDependencies) collectionOptions(watch time.Duration) tasklifecycle.CollectionOptions {
	var reported sync.Once
	return tasklifecycle.CollectionOptions{
		Watch: watch, ObserveSupervisor: deps.observeSupervisor,
		Supervisor: observationSupervisorOptions(deps.supervisorOptions, deps.supervisorLookup, deps.infrastructureRouting()),
		Catalog:    deps.providerCatalog(), Registry: deps.registry,
		ReportMaintenanceDeferral: func(err error) {
			if err != nil {
				reported.Do(func() { reportTaskMaintenanceDeferral(deps.reportDiagnostic, err) })
			}
		},
	}
}

func completedCollectionResponse(response Response, completion *tasklifecycle.CollectionCompletion, root string, finalErr error, providerSession macsession.Status) commandResult {
	result := collectionResult(response, completion.Outcome, completion.CollectionError)
	applyContinuationOffer(&result.response, root, completion.Continuation)
	if completion.ReleaseError != nil {
		result.err = finalErr
		result.code = 1
		result.response.setError(finalErr)
	}
	if completion.CollectionError == nil && completion.ReleaseError == nil {
		applyRejectedRecovery(&result.response, completion.RecoveryAvailable, providerSession)
	}
	return result
}

// prunedStatusFailure reports a retired task with the archival synopsis from
// its retirement record only. It never reconstructs an outcome or liveness:
// the response keeps the unknown defaults for both.
func prunedStatusFailure(ctx context.Context, store *taskdir.Store, id string, fact error) commandResult {
	response := newResponse("status")
	response.RootID, response.TaskID = store.RootID, id
	record, err := store.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return failed(response, errors.Join(fact, err), 1)
	}
	if record != nil {
		response.History = "pruned"
		response.Retirement = &RetirementResponse{ClosureKind: record.ClosureKind, Publication: string(record.Publication), ClosedAt: record.ClosedAt, RetiredAt: record.RetiredAt}
	}
	return failed(response, fact, 1)
}

func statusObservationResult(response Response, err error) commandResult {
	if err != nil && !tasklifecycle.IsPureSupervisorUncertaintyError(err) {
		return failed(response, err, 1)
	}
	return commandResult{response: response, code: 0, err: err}
}

func collectionResult(response Response, outcome *task.OutcomeRecord, collectErr error) commandResult {
	response.Outcome = outcome
	response.Payload = &outcome.Payload
	response.EvidenceSHA256 = outcome.EvidenceSHA256
	applyOutputDiagnostics(&response, outcome.Diagnostics)
	if outcome.Verdict == task.VerdictCommitted {
		response.Publication = task.PublicationCommitted.String()
		if collectErr != nil {
			return failed(response, collectErr, 1)
		}
		return commandResult{response: response, code: 0}
	}
	response.Publication = task.PublicationRejected.String()
	if collectErr != nil {
		return failed(response, collectErr, 1)
	}
	return commandResult{response: response, code: 4}
}

// A completed command's maintenance wake has its own existing finite lifetime.
func reportContextTaskMaintenance(parent context.Context, observer taskMaintenanceObserver, td *taskdir.TaskDir, report func(error)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), lifetimeCustodyReleaseTimeout)
	defer cancel()
	if err := observer.observeTask(ctx, td); err != nil {
		reportObservationDiagnostic(report, fmt.Errorf("delegate: task maintenance observation deferred: %w", err))
	}
}
