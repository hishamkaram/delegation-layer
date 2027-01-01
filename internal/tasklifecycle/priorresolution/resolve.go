package priorresolution

import (
	"context"
	"errors"

	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/priorhandoff"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func preparePredecessorResolution(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, predecessorReq *taskspec.TaskRecord, predecessorMeta *taskmeta.MetaRecord, options supervisorconfiguration.AdmissionOptions) (handedOff, submitted bool, resultErr error) {
	// A successor is admitted on these records, so each read here is proven.
	// The submission is read before the inspection whose barrier covers it: one
	// linked after that barrier is not acted on by this pass.
	submission, submitErr := td.ReadSubmission()
	inspection, err := td.InspectDurableContext(ctx)
	if err != nil {
		return false, false, continuationfailure.WithReason(continuationfailure.PredecessorObservationFailed, err)
	}
	if inspection.Terminal() {
		return false, true, nil
	}
	handedOff, err = priorhandoff.ReleaseInterrupted(ctx, td, predecessorReq)
	if err != nil || handedOff {
		return handedOff, false, err
	}
	if task.RecordAbsent(submitErr) {
		return false, false, nil
	}
	if submitErr != nil {
		return false, false, continuationfailure.WithReason(continuationfailure.PredecessorSubmissionUnavailable, submitErr)
	}
	if repairErr := supervisorretry.RepairQueueForSubmittedTask(ctx, store, submission, predecessorMeta, options); repairErr != nil {
		return false, false, continuationfailure.WithReason(continuationfailure.PredecessorReconciliationFailed, repairErr)
	}
	return false, true, nil
}

func ResolvePredecessor(store *taskdir.Store, options PredecessorOptions, request taskspec.TaskRecord, id string) (prior *taskspec.PriorSession, resultErr error) {
	return ResolvePredecessorContext(context.Background(), store, options, request, id)
}

func ResolvePredecessorContext(ctx context.Context, store *taskdir.Store, options PredecessorOptions, request taskspec.TaskRecord, id string) (*taskspec.PriorSession, error) {
	return ResolveCandidate(ctx, store, options, admissioncontinuation.ContinuationCandidate{Request: request}, id)
}

func ResolveCandidate(ctx context.Context, store *taskdir.Store, options PredecessorOptions, candidate admissioncontinuation.ContinuationCandidate, id string) (prior *taskspec.PriorSession, resultErr error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, err)
	}
	td, err := OpenContext(ctx, store, id)
	if err != nil {
		return nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, err)
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	predecessorReq, predecessorMeta, err := td.PreparedRecords()
	if err != nil {
		return nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, td.ProvePreparedRefusal(err))
	}
	prior, err = sessionref.ContinuationPrior(td, predecessorReq)
	if err != nil {
		return nil, continuationfailure.WithReason(continuationfailure.PredecessorSessionUnavailable, td.ProvePreparedRefusal(err))
	}
	if _, admissionErr := admissioncontinuation.ValidateContinuation(options.Admission, store.Root, *predecessorReq, *predecessorMeta, prior, candidate); admissionErr != nil {
		var conflict *taskspec.PredecessorConflictError
		if errors.As(admissionErr, &conflict) {
			admissionErr = td.ProvePreparedConflict(admissionErr)
		}
		return nil, continuationfailure.WithReason(continuationfailure.ValidationFailed, admissionErr)
	}
	handedOff, submitted, err := preparePredecessorResolution(ctx, store, td, predecessorReq, predecessorMeta, options.Supervisor)
	if err != nil {
		return nil, err
	}
	if handedOff {
		return prior, nil
	}
	if !submitted {
		return nil, continuationfailure.WithReason(continuationfailure.PredecessorSubmissionUnavailable, task.ErrRequestConflict)
	}
	if err = priortermination.PredecessorTerminatedContext(ctx, store.Root, td, predecessorReq, superroute.SupervisorOptions{AdmissionStore: store, Options: options.Supervisor.Control, Lookup: options.Supervisor.Lookup(), OpenStore: options.Supervisor.OpenStore, Routing: options.Supervisor.Routing}); err != nil {
		return nil, err
	}
	return prior, nil
}

// OpenContext opens a continuation predecessor. The store owns the
// classification of a predecessor whose history retention retired: it is
// ErrTaskPruned, never an ordinary missing record.
func OpenContext(ctx context.Context, store *taskdir.Store, id string) (*taskdir.TaskDir, error) {
	td, err := store.OpenTask(id)
	if err != nil {
		return nil, targetabsence.Task(store, id, store.ClassifyTaskAbsence(ctx, id, err))
	}
	return td, nil
}
