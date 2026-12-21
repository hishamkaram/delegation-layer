package priorrefusal

import (
	"context"
	"errors"
	"fmt"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspectionid "github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

// Candidate reports whether a failed creation can only be
// the opaque refusal of a prospective continuation's inspection worker. It
// admits no created, uncertain or submitted task, no cleanup fault, and no
// cause other than the worker's recorded unavailable outcome.
func Candidate(request dispatchrequest.DispatchRequest, base taskspec.TaskRecord, created taskcreation.CreationResult) bool {
	prior := base.PriorSession
	if request.ResumeTask == "" || prior == nil || prior.PredecessorTaskID != request.ResumeTask || base.RequestedConfig.Interactive {
		return false
	}
	if created.Stage != taskcreation.CreationAdmission || created.TaskRecord != taskcreation.CreationRecordUnobserved || created.Submission != nil {
		return false
	}
	err := created.Err()
	if err == nil || admissioncleanup.Fault(err) {
		return false
	}
	var staged *admissionfailure.StageError
	if !errors.As(err, &staged) || staged.Stage() != "inspect-provider" {
		return false
	}
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, admissionfailure.ErrInspectionWorkerUnavailable)
	})
}

// Pruned observes whether a prospective continuation
// was refused because its predecessor was retired by task retention. The
// worker that observed the retirement owns the attribution: its durable
// refusal must accompany a completed unavailable result for this exact
// request, and the store must still prove the retirement. It returns a pure
// task.ErrTaskPruned only when both proofs hold. Otherwise pruned is nil and
// observationErr carries any fault met while looking, which the caller joins
// to the original failure; an absent refusal is not a fault. The creation
// already failed and nothing follows from the answer but the failure the
// dispatch reports, so the journal is read as a report: no durability proof
// is issued and none can fail here.
func Pruned(ctx context.Context, store *taskdir.Store, base taskspec.TaskRecord) (pruned, observationErr error) {
	id, err := admissioninspectionid.OperationReportID(ctx, store, base)
	if err != nil {
		return nil, err
	}
	operation, err := inspectionop.LoadOperationReportContext(ctx, store, id)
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
	if refusal.Reason != inspectioncontract.RefusalPredecessorPruned || refusal.PredecessorTaskID != base.PriorSession.PredecessorTaskID {
		return nil, task.ErrEvidenceFault
	}
	retired, err := store.TaskRetiredContext(ctx, refusal.PredecessorTaskID)
	if err != nil || !retired {
		return nil, err
	}
	return fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, refusal.PredecessorTaskID), nil
}
