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
	if err := workspaceAdmissionTaskAbsent(ctx, store, resource, reservation); err != nil {
		return err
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

func workspaceAdmissionTaskAbsent(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	td, err := store.OpenTask(reservation.Subject.ID)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	request, _, readErr := td.PreparedRecords()
	if err = errors.Join(readErr, td.Close()); err != nil {
		return err
	}
	if request.Workspace != nil && request.Workspace.ID == resource.Request().WorkspaceID && request.Workspace.Reservation == reservation.Sequence && request.Workspace.RequestSHA256 == reservation.Subject.SHA256 {
		return workspace.ErrPending
	}
	return nil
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
