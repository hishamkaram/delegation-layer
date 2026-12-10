package tasklifecycle

import (
	"context"
	"errors"
	"fmt"

	admissioncore "github.com/hishamkaram/delegation-layer/internal/admission"
	"github.com/hishamkaram/delegation-layer/internal/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// inspectionRefusalCandidate reports whether a failed creation can only be
// the opaque refusal of a prospective continuation's inspection worker. It
// admits no created, uncertain or submitted task, no cleanup fault, and no
// cause other than the worker's recorded unavailable outcome.
func inspectionRefusalCandidate(request DispatchRequest, base task.TaskRecord, created CreationResult) bool {
	prior := base.PriorSession
	if request.ResumeTask == "" || prior == nil || prior.PredecessorTaskID != request.ResumeTask || base.RequestedConfig.Interactive {
		return false
	}
	if created.Stage != CreationAdmission || created.TaskRecord != CreationRecordUnobserved || created.Submission != nil {
		return false
	}
	err := created.Err()
	if err == nil || admissionCleanupFault(err) {
		return false
	}
	var staged *admissioncore.StageError
	if !errors.As(err, &staged) || staged.Stage() != "inspect-provider" {
		return false
	}
	return task.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, admissioncore.ErrInspectionWorkerUnavailable)
	})
}

// inspectionPredecessorPruned observes whether a prospective continuation
// was refused because its predecessor was retired by task retention. The
// worker that observed the retirement owns the attribution: its durable
// refusal must accompany a completed unavailable result for this exact
// request, and the store must still prove the retirement. It returns a pure
// task.ErrTaskPruned only when both proofs hold. Otherwise pruned is nil and
// observationErr carries any fault met while looking, which the caller joins
// to the original failure; an absent refusal is not a fault.
func inspectionPredecessorPruned(ctx context.Context, store *taskdir.Store, base task.TaskRecord) (pruned, observationErr error) {
	operation, err := admissioncore.LoadInspectionOperationContext(ctx, store, base)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	refusal, err := operation.ReadPredecessorRefusalContext(ctx)
	if closeErr := operation.Close(); closeErr != nil || err != nil {
		return nil, errors.Join(err, closeErr)
	}
	if refusal == nil {
		return nil, nil
	}
	if refusal.Reason != inspection.RefusalPredecessorPruned || refusal.PredecessorTaskID != base.PriorSession.PredecessorTaskID {
		return nil, task.ErrEvidenceFault
	}
	retired, err := store.TaskRetiredContext(ctx, refusal.PredecessorTaskID)
	if err != nil || !retired {
		return nil, err
	}
	return fmt.Errorf("%w: task %s", task.ErrTaskPruned, refusal.PredecessorTaskID), nil
}
