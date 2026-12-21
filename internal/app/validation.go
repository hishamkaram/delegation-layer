package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/admission/submission"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func submissionValidationStore(deps Dependencies) submission.SubmissionStoreOpener {
	return submissionValidationStoreContext(context.Background(), deps)
}

func submissionValidationStoreContext(ctx context.Context, deps Dependencies) submission.SubmissionStoreOpener {
	return func(root string) (*taskdir.Store, error) {
		return openStoreContext(ctx, root, deps.normalized().storeDependencies(), false)
	}
}

// submissionValidationRootContext re-reads a root's validated metadata and
// native identity without probes, locks or writes.
func submissionValidationRootContext(deps Dependencies) submission.SubmissionRootObserver {
	return func(ctx context.Context, root string) (pin taskdir.RootPin, resultErr error) {
		reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.normalized().storeDependencies().registry())
		if err != nil {
			return taskdir.RootPin{}, err
		}
		defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
		return reader.PinRootContext(ctx)
	}
}
