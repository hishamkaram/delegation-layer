package collection

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/rejection"
)

func finishCollection(ctx context.Context, observed CollectionResult, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, options CollectionOptions, outcome *taskoutcome.OutcomeRecord, collectErr error) (CollectionResult, error) {
	completion := &CollectionCompletion{Outcome: outcome, CollectionError: collectErr}
	observed.Completion = completion
	// Optional timeout metadata cannot replace a committed or rejected outcome.
	offer, offerErr := offerread.ObserveTimeoutContinuationContext(ctx, root, td, req, meta, options.Catalog)
	if offerErr == nil && offer != nil {
		completion.Continuation = offer
	}
	completion.ReleaseError = handoff.ReleaseContext(ctx, td, req, outcome)
	if completion.ReleaseError != nil {
		collectErr = errors.Join(collectErr, completion.ReleaseError)
	}
	publication := task.PublicationRejected
	if outcome.Verdict == task.VerdictCommitted {
		publication = task.PublicationCommitted
	}
	completion.RecoveryAvailable = rejection.RejectedRecoveryAvailableContext(ctx, td, options.Registry(), publication.String(), outcome, collectErr)
	return observed, collectErr
}
