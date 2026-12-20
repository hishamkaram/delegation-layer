// Package settlement commits a release after capture and reconciles checkout removal.
package settlement

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	actionselection "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/selection"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

var ErrCaptureUnavailable = errors.New("workspace capture is unavailable; checkout retained")

func CompleteCapture(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, receipt capturecontract.CaptureReceipt) error {
	action, err := resource.ReleaseAction(ctx, receipt.Subject)
	if err != nil {
		return err
	}
	if receipt.Status != "captured" && !action.Discard {
		return ErrCaptureUnavailable
	}
	if err = resource.RecordRelease(ctx, releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: action.WorkspaceID, OperationID: action.ID, Discard: action.Discard}); err != nil {
		return err
	}
	return ReconcileRemoval(ctx, store, resource, deps, false)
}

// Both acknowledgement and recovery bind the receipt to the closed use.
// Discard permits a failed capture, never a different action or disposition.
func ClosedReceipt(ctx context.Context, resource *workspaceresource.Resource, reservation usecontract.Reservation, closed usecontract.ReservationClosed) (capturecontract.CaptureReceipt, error) {
	if closed.CaptureID == "" {
		return capturecontract.CaptureReceipt{}, task.ErrEvidenceFault
	}
	receipt, err := resource.CaptureReceipt(ctx, closed.CaptureID)
	if err != nil {
		return capturecontract.CaptureReceipt{}, err
	}
	if receipt.Subject != reservation.Subject || receipt.Status != closed.Disposition {
		return capturecontract.CaptureReceipt{}, taskfault.ErrIdentityMismatch
	}
	return receipt, nil
}

func ReconcileClosedCapture(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, reservation usecontract.Reservation) error {
	obligation, err := resource.CaptureObligation(ctx, reservation.Sequence)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if obligation.Predecessor != nil {
		return nil
	}
	if obligation.Subject != reservation.Subject {
		return taskfault.ErrIdentityMismatch
	}
	closed, err := resource.ReservationClosed(ctx, reservation.Sequence)
	if err != nil {
		return err
	}
	receipt, err := ClosedReceipt(ctx, resource, reservation, closed)
	if err != nil {
		return err
	}
	action, err := resource.ReleaseAction(ctx, obligation.Subject)
	if err != nil {
		return err
	}
	if receipt.Status != "captured" && !action.Discard {
		return nil
	}
	return CompleteCapture(ctx, store, resource, deps, receipt)
}

func ReconcileRemoval(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, retry bool) (resultErr error) {
	release, err := resource.Release(ctx)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = resource.Removed(ctx); err == nil {
		return nil
	} else if !task.RecordAbsent(err) {
		return err
	}
	subject, err := RemovalSubject(release)
	if err != nil {
		return err
	}
	operation, err := actionselection.Latest(ctx, store, resource, workspace.OperationRemove, subject)
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	if operation != nil {
		completed, operationErr := reconcileExistingWorkspaceRemoval(ctx, resource, store, operation, release, deps, retry)
		if completed {
			return operationErr
		}
	}
	budget, err := workspaceReleaseBudget(ctx, resource, release)
	if err != nil {
		return err
	}
	return submitWorkspaceRemoval(ctx, store, resource, deps, release, budget)
}

func reconcileExistingWorkspaceRemoval(ctx context.Context, resource *workspaceresource.Resource, store *taskdir.Store, operation *workspaceoperation.Operation, release releasecontract.ReleaseRecord, deps wssubmission.OperationOptions, retry bool) (completed bool, resultErr error) {
	_, _, completionErr := wsresult.AcceptedOperation(ctx, store, operation)
	if completionErr == nil {
		return true, errors.Join(resource.RecordRemoved(ctx, release.OperationID), operation.Close())
	}
	if wspending.PendingError(completionErr) {
		return true, errors.Join(completionErr, wssubmission.ScheduleExistingOperation(ctx, store, operation, deps), operation.Close())
	}
	// Only a resolved result may retire this helper; an unproven one may
	// still be its success.
	if !retry || !wsresult.Resolved(completionErr) {
		return true, errors.Join(completionErr, operation.Close())
	}
	if _, err := wsclosure.OperationClosed(ctx, operation); err != nil {
		return true, errors.Join(err, operation.Close())
	}
	if err := operation.Close(); err != nil {
		return true, err
	}
	return false, nil
}

func workspaceReleaseBudget(ctx context.Context, resource *workspaceresource.Resource, release releasecontract.ReleaseRecord) (time.Duration, error) {
	action, err := resource.ReadReleaseAction(ctx, release.OperationID)
	if err != nil {
		return 0, err
	}
	if action.Discard != release.Discard {
		return 0, taskfault.ErrIdentityMismatch
	}
	return time.Duration(action.BudgetNanos), nil
}

func submitWorkspaceRemoval(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, release releasecontract.ReleaseRecord, budget time.Duration) (resultErr error) {
	subject, err := RemovalSubject(release)
	if err != nil {
		return err
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return err
	}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, wssubmission.OperationSpec{Purpose: "remove-" + id + ".json", Kind: workspace.OperationRemove, Subject: subject, Budget: budget, Discard: release.Discard}, nil)
	defer func() { resultErr = errors.Join(resultErr, wssubmission.CloseOperation(operation)) }()
	if err != nil {
		return err
	}
	return workspace.ErrPending
}

func RemovalSubject(release releasecontract.ReleaseRecord) (usecontract.Subject, error) {
	data, err := controlrecord.MarshalCanonical(release)
	if err != nil {
		return usecontract.Subject{}, err
	}
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: release.OperationID, SHA256: taskdigest.ComputeSHA256(data)}, nil
}
