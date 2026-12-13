package app

import (
	"context"
	"errors"

	admissioncore "github.com/hishamkaram/delegation-layer/internal/admission"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

func submissionValidationStore(deps Dependencies) admissioncore.SubmissionStoreOpener {
	return submissionValidationStoreContext(context.Background(), deps)
}

func submissionValidationStoreContext(ctx context.Context, deps Dependencies) admissioncore.SubmissionStoreOpener {
	return func(root string) (*taskdir.Store, error) {
		return openStoreContext(ctx, root, deps.normalized().storeDependencies(), false)
	}
}

// submissionValidationRootContext re-reads a root's validated metadata and
// native identity without probes, locks or writes.
func submissionValidationRootContext(deps Dependencies) admissioncore.SubmissionRootObserver {
	return func(ctx context.Context, root string) (pin taskdir.RootPin, resultErr error) {
		reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.normalized().storeDependencies().registry())
		if err != nil {
			return taskdir.RootPin{}, err
		}
		defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
		return reader.PinRootContext(ctx)
	}
}

func submissionCommandResult(response Response, submitted tasklifecycle.SubmissionResult) commandResult {
	applyTaskObservation(&response, submitted.Observation, "")
	result := commandResult{response: response, code: 0}
	if submitted.Failure != nil {
		fallback := 1
		if submitted.Stage == tasklifecycle.SubmissionProfile || submitted.Stage == tasklifecycle.SubmissionRunner || submitted.Stage == tasklifecycle.SubmissionRunnerValidation {
			fallback = 2
		}
		code := fallback
		if submitted.Stage != tasklifecycle.SubmissionRecords {
			code = classifyCode(submitted.Failure, fallback)
		}
		result = failed(response, submitted.Failure, code)
	}
	mergeCommandClose(&result, func() error { return submitted.PermitReleaseError })
	mergeCommandClose(&result, func() error { return submitted.TaskCloseError })
	return result
}
