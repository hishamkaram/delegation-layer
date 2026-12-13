package tasklifecycle

import (
	"context"
	"errors"
	"time"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Collect(root string, td *taskdir.TaskDir, options CollectionOptions) (CollectionResult, error) {
	return CollectContext(context.Background(), root, td, options)
}

func CollectContext(ctx context.Context, root string, td *taskdir.TaskDir, options CollectionOptions) (CollectionResult, error) {
	if ctx == nil {
		return CollectionResult{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return CollectionResult{}, err
	}

	req, meta, err := td.PreparedRecords()
	if err != nil {
		return CollectionResult{}, err
	}
	return collectPrepared(ctx, root, td, req, meta, options)
}

func collectPrepared(ctx context.Context, root string, td *taskdir.TaskDir, req *task.TaskRecord, meta *task.MetaRecord, options CollectionOptions) (CollectionResult, error) {
	observed := CollectionResult{}
	deadline := time.Now().Add(options.Watch)
	nextSupervisorReconcile := time.Time{}
	for {
		// Each pass owns the derived offer. A finished outcome must never be
		// finalized beside an earlier pass's offer.
		observed.Continuation = nil
		outcome, collectErr := collectWithInteraction(ctx, td, meta.Predicate, &observed.Observation)
		if outcome != nil {
			return finishCollection(ctx, observed, root, td, req, meta, options, outcome, collectErr)
		}
		if handled, settlementErr := observeCollectionSettlement(ctx, td, &observed, collectErr); handled {
			return observed, settlementErr
		}

		var supervisorErr error
		nextSupervisorReconcile, supervisorErr = reconcileCollectionTimeoutIfActive(ctx, deadline, nextSupervisorReconcile, root, td, req, meta, options, &observed.Observation)
		inspection, inspectErr := td.InspectContext(ctx)
		if inspection != nil {
			observed.Inspection = inspection
		}
		descriptors, descriptorErr := td.LogDescriptorsContext(ctx)
		observed.Raw = descriptors
		if winner, terminalErr, handled := CollectionInspectionOutcome(inspection, collectErr, inspectErr, descriptorErr); handled {
			return finishCollection(ctx, observed, root, td, req, meta, options, winner, terminalErr)
		}
		passErr := errors.Join(collectErr, inspectErr, descriptorErr, supervisorErr)
		if passErr != nil && !IsPureCollectionPendingError(passErr) {
			return observed, passErr
		}
		// Durable records can change between passes, so every pass re-derives
		// the offer, including its absence.
		if offerErr := refreshContinuation(ctx, &observed, root, td, req, meta, options.Catalog); offerErr != nil {
			return observed, errors.Join(passErr, offerErr)
		}
		if collectionAttemptEnded(&observed, inspection, inspectErr) {
			return observed, nil
		}
		if CollectionWatchExpired(options.Watch, deadline) || !waitForCollectionContext(ctx, deadline) {
			return finishCollectionWatch(ctx, observed)
		}
	}
}

func finishCollectionWatch(ctx context.Context, observed CollectionResult) (CollectionResult, error) {
	if err := ctx.Err(); err != nil {
		return observed, err
	}
	observed.Pending, observed.Waiting = PendingPublication, true
	return observed, nil
}

// refreshContinuation replaces the pass's offer with its derived one,
// including its absence, and reports only a concrete failure. An interrupted
// pass re-reads its raw streams: the interruption was decided from records
// read after the pass's raw sample, so it reports the streams the closed turn
// actually left. A concrete evidence fault is then the result, and the
// optional continuation offer never rides along with it.
func refreshContinuation(ctx context.Context, observed *CollectionResult, root string, td *taskdir.TaskDir, req *task.TaskRecord, meta *task.MetaRecord, catalog commonprovider.Catalog) error {
	offer, err := ObserveTimeoutContinuationContext(ctx, root, td, req, meta, catalog)
	observed.Continuation = offer
	if err != nil && !IsPureCollectionPendingError(err) {
		return err
	}
	if !observed.Interrupted() {
		return nil
	}
	if observed.Raw, err = td.LogDescriptorsContext(ctx); err != nil {
		observed.Continuation = nil
	}
	return err
}

// collectionAttemptEnded classifies the observations that end this attempt
// before its watch deadline. It never changes publication or native closure.
func collectionAttemptEnded(observed *CollectionResult, inspection *taskdir.TaskInspection, inspectErr error) bool {
	if inspectErr == nil && inspection.Terminal() {
		return true
	}
	if observed.Pending == PendingLifetimeFinalization {
		observed.Waiting = true
		return true
	}
	// A closure-proven interruption has no runner left to publish; do not wait.
	if observed.Interrupted() {
		return true
	}
	if InteractionWaiting(observed.Interaction) {
		observed.Pending, observed.Waiting = PendingInteraction, true
		return true
	}
	return false
}

func finishCollection(ctx context.Context, observed CollectionResult, root string, td *taskdir.TaskDir, req *task.TaskRecord, meta *task.MetaRecord, options CollectionOptions, outcome *task.OutcomeRecord, collectErr error) (CollectionResult, error) {
	completion := &CollectionCompletion{Outcome: outcome, CollectionError: collectErr}
	observed.Completion = completion
	// Optional timeout metadata cannot replace a committed or rejected outcome.
	offer, offerErr := ObserveTimeoutContinuationContext(ctx, root, td, req, meta, options.Catalog)
	if offerErr == nil && offer != nil {
		completion.Continuation = offer
	}
	completion.ReleaseError = ReleaseContinuationSessionContext(ctx, td, req, outcome)
	if completion.ReleaseError != nil {
		collectErr = errors.Join(collectErr, completion.ReleaseError)
	}
	publication := task.PublicationRejected
	if outcome.Verdict == task.VerdictCommitted {
		publication = task.PublicationCommitted
	}
	completion.RecoveryAvailable = RejectedRecoveryAvailableContext(ctx, td, options.Registry(), publication.String(), outcome, collectErr)
	return observed, collectErr
}

func CollectAttempt(td *taskdir.TaskDir, predicate task.PredicateRef) (*task.OutcomeRecord, error) {
	return CollectAttemptContext(context.Background(), td, predicate)
}

func CollectAttemptContext(ctx context.Context, td *taskdir.TaskDir, predicate task.PredicateRef) (*task.OutcomeRecord, error) {
	outcome, cleanupErr, collectErr := td.CollectContext(ctx, predicate)
	return outcome, errors.Join(cleanupErr, collectErr)
}

func observeCollectionSettlement(ctx context.Context, td *taskdir.TaskDir, observed *CollectionResult, collectErr error) (bool, error) {
	if collectErr != nil && !IsPureCollectionPendingError(collectErr) {
		return false, nil
	}
	inspection, err := td.InspectContext(ctx)
	if err != nil {
		return true, err
	}
	observed.OperatorDisposition, err = ObserveAdministrativeSettlement(ctx, td, inspection)
	if err != nil {
		return true, err
	}
	if observed.OperatorDisposition == nil {
		return false, nil
	}
	observed.Inspection = inspection
	observed.Admission, observed.AdmissionObserved = task.AdmissionAdmitted, true
	observed.Liveness, observed.LivenessObserved = task.LivenessUndetermined, true
	return true, nil
}
