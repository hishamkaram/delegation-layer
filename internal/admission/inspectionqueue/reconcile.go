package inspectionqueue

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	inspectionstage "github.com/hishamkaram/delegation-layer/internal/inspection/operation/stage"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A matched queue row cannot replace a failed local receipt or launch
// check. A proven closure, however, may race with a stale Stashed row:
// let the observer read the already committed terminal proof in that case.
func inspectionLaunchOutcome(err error) error {
	if err == nil || inspectionstage.OnlyStageCleanup(err) || prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.DecisionIs(cause, task.ErrTerminalTask) || prooferr.DecisionIs(cause, lifetimerecord.ErrLifetimeUnlaunched)
	}) {
		return err
	}
	return journalfault.MarkRead(err)
}

// requireInspectionReceipt keeps the staged submission commit as the sole
// creator of inspection admission authority. Later queue observations only
// validate the exact numeric task they were already authorized to observe.
func RequireInspectionReceipt(ctx context.Context, operation *inspectionop.Operation, numericTaskID int64) error {
	if operation == nil || numericTaskID < 0 {
		return task.ErrEvidenceFault
	}
	receipt, err := operation.ReceiptContext(ctx)
	if err != nil {
		if task.RecordAbsent(err) {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return journalfault.MarkRead(err)
	}
	if receipt.NumericTaskID == nil || *receipt.NumericTaskID != numericTaskID {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Reconcile(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, identity queueprotocol.InspectionIdentity, commit pueue.InspectionObservationCommit, reportStageCleanup func(error)) (queueobservation.InspectionObservation, error) {
	if DeadlineReached(ctx, operation) {
		return queueobservation.InspectionObservation{}, inspectioncontract.ErrAdmissionExpired
	}
	committed := commit
	if commit != nil {
		committed = func(observation queueobservation.InspectionObservation) error {
			if observation.Job.State == queueprotocol.StateStashed {
				return nil
			}
			return commit(observation)
		}
	}
	observation, observeErr := supervisor.ReconcileInspectionWithLease(ctx, identity, committed)
	if journalfault.ReadFault(observeErr) {
		return observation, observeErr
	}
	if DeadlineReached(ctx, operation) {
		// The supervisor observation may reach the deadline with either an
		// in-flight status command or a terminal failed worker. The persisted
		// admission deadline is authoritative in both cases. Preserve a pending
		// command in the error so its supervisor lease outlives this caller.
		return observation, prooferr.Classify(inspectioncontract.ErrAdmissionExpired, observeErr)
	}
	if observeErr == nil && observation.Matched && observation.Job.State == queueprotocol.StateStashed {
		return recoverStagedInspectionObservation(ctx, operation, supervisor, observation, commit, reportStageCleanup)
	}
	return observation, observeErr
}

func recoverStagedInspectionObservation(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, observation queueobservation.InspectionObservation, commit pueue.InspectionObservationCommit, reportStageCleanup func(error)) (queueobservation.InspectionObservation, error) {
	var cleanup error
	receiptCommit := func(current queueobservation.InspectionObservation) error {
		err := operation.RecordReceiptContext(ctx, current.Job.ID)
		if inspectionstage.OnlyStageCleanup(err) {
			// A proven receipt still needs the current permission check.
			// Report the leftover stage outside the supervisor lease.
			cleanup = err
			return nil
		}
		return inspectionLaunchOutcome(err)
	}
	check := func(locked context.Context) error {
		return inspectionLaunchOutcome(operation.CheckLaunchPermission(locked))
	}
	root := filepath.Dir(filepath.Dir(observation.Binding.ConfigPath))
	receiptMatches := func(id int64) error {
		receipt, receiptErr := operation.ReceiptContext(ctx)
		if receiptErr != nil {
			return journalfault.MarkRead(receiptErr)
		}
		if receipt.NumericTaskID == nil || *receipt.NumericTaskID != id {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	recovered, err := supervisorstaged.RecoverStagedAuxiliaryObservationChecked(ctx, supervisor, root, observation, receiptCommit, receiptMatches, commit, check)
	reportSubmissionStageCleanup(reportStageCleanup, cleanup)
	return recovered, err
}
