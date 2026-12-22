package collection

import (
	"context"
	"errors"
	"time"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectwinner"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/operatorview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/removal"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopwatch"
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

func collectPrepared(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, options CollectionOptions) (CollectionResult, error) {
	observed := CollectionResult{}
	deadline := time.Now().Add(options.Watch)
	nextSupervisorReconcile := time.Time{}
	for {
		// Each pass owns the derived offer. A finished outcome must never be
		// finalized beside an earlier pass's offer.
		observed.Continuation = nil
		outcome, collectErr := collectattempt.WithInteraction(ctx, td, meta.Predicate, &observed.Observation)
		if outcome != nil {
			return finishCollection(ctx, observed, root, td, req, meta, options, outcome, collectErr)
		}
		if handled, settlementErr := endCollectionPassEarly(ctx, td, &observed, collectErr); handled {
			return observed, settlementErr
		}

		var supervisorErr error
		nextSupervisorReconcile, supervisorErr = stopwatch.ReconcileIfActive(ctx, deadline, nextSupervisorReconcile, root, td, req, meta, stopwatch.Options{Watch: options.Watch, ObserveSupervisor: options.ObserveSupervisor, Supervisor: options.Supervisor, ReportMaintenanceDeferral: options.ReportMaintenanceDeferral}, &observed.Observation)
		// A stop observation this pass could not prove ends it before a
		// winner from the fallback inspection can be finished beside it.
		if errors.Is(supervisorErr, prooferr.ErrUncertainDurability) {
			return observed, errors.Join(collectErr, supervisorErr)
		}
		inspection, inspectErr, descriptorErr := observeCollectionFallback(ctx, td, &observed)
		if winner, terminalErr, handled := collectwinner.CollectionInspectionOutcome(inspection, collectErr, inspectErr, descriptorErr); handled {
			return finishCollection(ctx, observed, root, td, req, meta, options, winner, terminalErr)
		}
		passErr := errors.Join(collectErr, inspectErr, descriptorErr, supervisorErr)
		if passErr != nil && !collectionwait.PendingOnly(passErr) {
			return observed, passErr
		}
		// Durable records can change between passes, so every pass re-derives
		// the offer, including its absence.
		if offerErr := refreshContinuation(ctx, &observed, root, td, req, meta, options.Catalog); offerErr != nil {
			return observed, errors.Join(passErr, offerErr)
		}
		if decision, ended := collectionwait.Conclude(observed.Observation, inspection, inspectErr); ended {
			observed.Pending, observed.Waiting = decision.Pending, decision.Waiting
			return observed, nil
		}
		if collectionwait.Expired(options.Watch, deadline) || !collectionwait.Next(ctx, deadline) {
			return finishCollectionWatch(ctx, observed)
		}
	}
}

// observeCollectionFallback records the pass's passive inspection and raw
// stream descriptors.
func observeCollectionFallback(ctx context.Context, td *taskdir.TaskDir, observed *CollectionResult) (*taskfacts.TaskInspection, error, error) {
	inspection, inspectErr := td.InspectContext(ctx)
	if inspection != nil {
		observed.Inspection = inspection
	}
	descriptors, descriptorErr := td.LogDescriptorsContext(ctx)
	observed.Raw = descriptors
	return inspection, inspectErr, descriptorErr
}

func finishCollectionWatch(ctx context.Context, observed CollectionResult) (CollectionResult, error) {
	if err := ctx.Err(); err != nil {
		return observed, err
	}
	observed.Pending, observed.Waiting = projected.PendingPublication, true
	return observed, nil
}

// refreshContinuation replaces the pass's offer with its derived one,
// including its absence, and reports only a concrete failure. An interrupted
// pass re-reads its raw streams: the interruption was decided from records
// read after the pass's raw sample, so it reports the streams the closed turn
// actually left. A concrete evidence fault is then the result, and the
// optional continuation offer never rides along with it.
func refreshContinuation(ctx context.Context, observed *CollectionResult, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, catalog commonprovider.Catalog) error {
	offer, err := offerread.ObserveTimeoutContinuationContext(ctx, root, td, req, meta, catalog)
	observed.Continuation = offer
	if err != nil && !collectionwait.PendingOnly(err) {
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

// endCollectionPassEarly ends a pass before its fallback inspection. A
// publication this pass could not prove is not recovered from that inspection
// as a winner; a later collection reports it.
func endCollectionPassEarly(ctx context.Context, td *taskdir.TaskDir, observed *CollectionResult, collectErr error) (bool, error) {
	if errors.Is(collectErr, prooferr.ErrUncertainDurability) {
		return true, collectErr
	}
	return observeCollectionSettlement(ctx, td, observed, collectErr)
}

func observeCollectionSettlement(ctx context.Context, td *taskdir.TaskDir, observed *CollectionResult, collectErr error) (bool, error) {
	if collectErr != nil && !collectionwait.PendingOnly(collectErr) {
		return false, nil
	}
	inspection, err := td.InspectContext(ctx)
	if err != nil {
		return true, err
	}
	observed.OperatorDisposition, err = operatorview.ObserveAdministrativeSettlement(ctx, td, inspection)
	if err != nil {
		return true, err
	}
	if observed.OperatorDisposition == nil {
		removed, err := removal.Observe(ctx, td, inspection, &observed.Observation)
		return removed || err != nil, err
	}
	observed.Inspection = inspection
	observed.Admission, observed.AdmissionObserved = task.AdmissionAdmitted, true
	observed.Liveness, observed.LivenessObserved = task.LivenessUndetermined, true
	return true, nil
}
