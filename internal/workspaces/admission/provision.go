package admission

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsdispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func provisionIfNeeded(ctx context.Context, _ wsdispatch.DispatchRequest, deps wssubmission.OperationOptions, store *taskdir.Store, managed *Admission, budget time.Duration) (registrationcontract.Registration, error) {
	resource := managed.resource
	registration, registrationErr := resource.Registration(ctx)
	if registrationErr != nil && !task.RecordAbsent(registrationErr) {
		return registration, registrationErr
	}
	attempt, err := resource.ResolveAdmissionAttempt(ctx, managed.reservation.Sequence, managed.reservation.Subject)
	if err != nil {
		return registration, err
	}
	purpose, err := attempt.ProvisionPurpose()
	if err != nil {
		return registration, err
	}
	_, purposeErr := resource.AssociatedOperation(ctx, purpose)
	if purposeErr != nil && !task.RecordAbsent(purposeErr) {
		return registration, purposeErr
	}
	if registrationErr == nil && task.RecordAbsent(purposeErr) {
		return registration, RequireProvisionHelpersClosed(ctx, store, resource)
	}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, wssubmission.OperationSpec{
		Purpose: purpose, Kind: workspace.OperationProvision, Subject: managed.reservation.Subject, Budget: budget,
	}, nil)
	if operation != nil {
		managed.operationID = operation.Request().OperationID
	}
	if err = errors.Join(err, wssubmission.CloseOperation(operation)); err != nil {
		return registration, err
	}
	if err = ctx.Err(); err != nil {
		return registration, errors.Join(workspace.ErrPending, err)
	}
	return awaitProvision(ctx, store, resource, managed.operationID)
}

// Registration visibility is not process closure. A reused checkout cannot
// admit a provider while any provision helper still owns its native lifetime.
func RequireProvisionHelpersClosed(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource) error {
	ids, err := resource.OperationIDs(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, id := range ids {
		operation, loadErr := workspaceoperation.LoadOperation(ctx, store, id)
		if loadErr != nil {
			return loadErr
		}
		var proofErr error
		if operation.Request().WorkspaceID != resource.Request().WorkspaceID {
			proofErr = taskfault.ErrIdentityMismatch
		} else if operation.Request().Kind == workspace.OperationProvision {
			found = true
			_, proofErr = wsclosure.OperationClosed(ctx, operation)
		}
		if err = errors.Join(proofErr, operation.Close()); err != nil {
			return err
		}
	}
	if !found {
		return task.ErrEvidenceFault
	}
	return nil
}

// The registration read follows an accepted helper; its own deadline is not a
// pending helper.
func awaitProvision(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string) (registrationcontract.Registration, error) {
	if err := observeProvision(ctx, store, operationID); err != nil {
		return registrationcontract.Registration{}, wspending.PendingAtDeadline(ctx, err)
	}
	return resource.Registration(ctx)
}

func observeProvision(ctx context.Context, store *taskdir.Store, operationID string) (resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	for {
		_, _, err = wsresult.AcceptedOperation(ctx, store, operation)
		if err == nil {
			return nil
		}
		if !errors.Is(err, workspace.ErrPending) || !wspending.PendingError(err) {
			return err
		}
		if err = WaitObservation(ctx); err != nil {
			return errors.Join(workspace.ErrPending, err)
		}
	}
}

func WaitObservation(ctx context.Context) error {
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
