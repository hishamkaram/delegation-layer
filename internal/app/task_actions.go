package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

func cancel(a Arguments, deps Dependencies) commandResult {
	return cancelContext(context.Background(), a, deps)
}

func cancelContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.Connector.outputPolicy }()
	response := newResponse("cancel")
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

	response.RootID, response.TaskID = store.RootID, a.TaskID
	observed, err := tasklifecycle.CancelWithRequestIDContext(ctx, root, td, a.remoteCancelID, deps.supervisorControlScope(), deps.supervisorLookup(), deps.supervisorControlClientOpener())
	err = prunedTaskError(ctx, store, a.TaskID, err)
	fillInspection(&response, observed.Inspection)
	if observed.Stop != nil {
		stop := stopOutcomeResponse(*observed.Stop)
		response.Stop = &stop
	}
	if observed.StopsRead {
		response.Stops = stopResponses(observed.Stops)
	}
	if err != nil {
		code := 1
		if observed.Failure == tasklifecycle.CancellationFailureSubmissionRead {
			code = classifyCode(err, code)
		}
		return failed(response, err, code)
	}
	return commandResult{response: response, code: 0}
}

func logs(a Arguments, deps storeDependencies) (result commandResult) {
	return logsContext(context.Background(), a, deps)
}

func logsContext(ctx context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	response := newResponse("logs")
	root, err := tasklifecycle.ResolveRoot(a.Root)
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
		return failed(response, prunedTaskError(ctx, store, a.TaskID, err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	inspection, descriptors, err := tasklifecycle.ReadLogsContext(ctx, td)
	err = prunedTaskError(ctx, store, a.TaskID, err)
	fillInspection(&response, inspection)
	response.Raw = descriptors
	if err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response, code: 0}
}

func recheck(a Arguments, deps storeDependencies) (result commandResult) {
	response := newResponse("recheck")
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 2)
	}
	store, err := openStore(root, deps, false)
	if err != nil {
		code := 1
		if errors.Is(err, task.ErrUnsupportedSchema) {
			code = 2
		}
		return failed(response, err, code)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		if classified, changed := taskTargetFailure(context.Background(), store, a.TaskID, err); changed {
			return failed(response, classified, 1)
		}
		code := 1
		if errors.Is(err, os.ErrNotExist) {
			code = 2
		}
		return failed(response, err, code)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	return recheckTask(response, store, td, deps.registry())
}

func recheckTask(response Response, store *taskdir.Store, td *taskdir.TaskDir, registry predicate.Registry) commandResult {
	result, err := tasklifecycle.Recheck(td, registry)
	fillInspection(&response, result.Inspection)
	if classified, changed := taskTargetFailure(context.Background(), store, td.TaskID, err); changed {
		// A task retired after it was opened is the public task_pruned fact.
		return failed(response, classified, 1)
	}
	if err != nil {
		return failed(response, err, recheckFailureCode(result.Stage, err))
	}
	assessment := result.Assessment
	response.Recheck = recheckResponse(assessment, td.Dir)
	response.Error = ""
	response.Failure = nil
	response.Diagnostics = nil
	applyOutputDiagnostics(&response, assessment.Report.Diagnostics)
	if assessment.Report.Status == task.RecheckStatusRecovered {
		return commandResult{response: response, code: 0}
	}
	return commandResult{response: response, code: 4}
}

func recheckFailureCode(stage tasklifecycle.RecheckStage, err error) int {
	switch stage {
	case tasklifecycle.RecheckEligibility, tasklifecycle.RecheckInterpreter:
		return 2
	case tasklifecycle.RecheckAssessment:
		if errors.Is(err, predicate.ErrRecoveryUnsupported) || errors.Is(err, predicate.ErrRecoveryAmbiguous) || errors.Is(err, task.ErrRecheckNotRejected) || errors.Is(err, task.ErrUnsupportedSchema) {
			return 2
		}
	case tasklifecycle.RecheckInspection:
		if errors.Is(err, task.ErrUnsupportedSchema) {
			return 2
		}
	}
	return 1
}

func recheckResponse(result *taskdir.RecheckResult, taskPath string) *RecheckResponse {
	if result == nil || result.Report == nil {
		return nil
	}
	report := result.Report
	response := &RecheckResponse{
		Status:               report.Status,
		AssessmentID:         report.AssessmentID,
		SourceOutcomeSHA256:  report.SourceOutcomeSHA256,
		SourceSealSHA256:     report.SourceSealSHA256,
		SourceEvidenceSHA256: report.SourceEvidenceSHA256,
		SourcePredicate:      report.SourcePredicate,
		Target:               report.TargetPredicate,
		ReportPath:           filepath.Join(taskPath, result.ReportPath),
		Diagnostics:          task.CloneOutputDiagnostics(report.Diagnostics),
	}
	if report.Result != nil {
		answer := *report.Result
		response.Answer = &answer
		response.AnswerPath = filepath.Join(taskPath, result.AnswerPath)
	}
	return response
}
