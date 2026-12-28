// Package recovery closes an unlaunched admission only after its helpers and inspection close.
package recovery

import (
	"context"
	"errors"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func ReconcileUnlaunchedAdmission(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, recoverInspection wssubmission.InspectionRecovery) (resultErr error) {
	if reservation.Subject.Kind != usecontract.SubjectAdmission {
		return task.ErrEvidenceFault
	}
	held, err := HeldBySavedTask(ctx, store, resource, reservation)
	if err != nil {
		return err
	}
	if held {
		return workspace.ErrPending
	}
	ids, err := resource.OperationIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		operation, loadErr := workspaceoperation.LoadOperation(ctx, store, id)
		if loadErr != nil {
			return loadErr
		}
		var closeErr error
		if operation.Request().Subject == reservation.Subject {
			_, closeErr = wsclosure.OperationClosed(ctx, operation)
		}
		if err = errors.Join(closeErr, operation.Close()); err != nil {
			return err
		}
	}
	if err = AdmissionInspectionClosed(ctx, store, resource, reservation, recoverInspection); err != nil {
		return err
	}
	return resource.RecordAdmissionAborted(ctx, reservation)
}

// HeldBySavedTask reports whether the admitted task saved a request bound to
// this exact reservation. Such a reservation is never aborted: only its task can
// finish the use.
func HeldBySavedTask(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	request, exists, err := store.SavedRequest(reservation.Subject.ID)
	if err != nil || !exists {
		return false, err
	}
	binding := request.Workspace
	return binding != nil && binding.ID == resource.Request().WorkspaceID && binding.Reservation == reservation.Sequence && binding.RequestSHA256 == reservation.Subject.SHA256, nil
}

func AdmissionInspectionClosed(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, recoverInspection wssubmission.InspectionRecovery) (resultErr error) {
	attempt, err := resource.ResolveAdmissionAttempt(ctx, reservation.Sequence, reservation.Subject)
	if err != nil {
		return err
	}
	identity, err := attempt.InspectionOperationID()
	if err != nil {
		return err
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, identity)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	binding := operation.Request().Task.Workspace
	if binding == nil || binding.ID != resource.Request().WorkspaceID || binding.Reservation != reservation.Sequence || binding.RequestSHA256 != reservation.Subject.SHA256 {
		return taskfault.ErrIdentityMismatch
	}
	if recoverInspection == nil {
		return task.ErrEvidenceFault
	}
	if err = recoverInspection(ctx, operation); err != nil {
		return err
	}
	_, err = wsclosure.ReadDurableProof(ctx, operation)
	return err
}
