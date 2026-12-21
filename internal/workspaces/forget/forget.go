// Package forget binds a forget operation to its original intent and resumes it without renewing the deadline.
package forget

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	actionselection "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/selection"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func BeginForget(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	if _, done, err := workspaceForgetAlreadyComplete(ctx, resource); done {
		if err == nil {
			ack = wsacknowledgement.ConfirmedAction("")
		}
		return ack, err
	}
	if err := requireWorkspaceForgetReady(ctx, resource); err != nil {
		return ack, err
	}
	if _, err := EnsureForgetIntent(ctx, store, resource, budget); err != nil {
		return ack, err
	}
	operationID, _, resultErr := ReconcileForgetOperation(ctx, store, resource, deps, true, budget)
	ack = wsacknowledgement.ConfirmedAction(operationID)
	return ack, resultErr
}

func workspaceForgetAlreadyComplete(ctx context.Context, resource *workspaceresource.Resource) (operationID string, done bool, resultErr error) {
	forgotten, err := resource.Forgotten(ctx)
	if err == nil {
		return forgotten.OperationID, true, nil
	}
	if !task.RecordAbsent(err) {
		return "", true, err
	}
	return "", false, nil
}

func requireWorkspaceForgetReady(ctx context.Context, resource *workspaceresource.Resource) error {
	if _, err := resource.Removed(ctx); err != nil {
		if task.RecordAbsent(err) {
			return workspace.ErrBusy
		}
		return err
	}
	if _, err := resource.Reservation(ctx); err == nil {
		return workspace.ErrBusy
	} else if !task.RecordAbsent(err) {
		return err
	}
	return nil
}

func ReconcileForgetOperation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, retry bool, budget time.Duration) (operationID string, handled bool, resultErr error) {
	intent, err := resource.ForgetIntent(ctx)
	if task.RecordAbsent(err) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	subject, err := wsbinding.ForgetSubject(intent)
	if err != nil {
		return "", true, err
	}
	latest, err := actionselection.Latest(ctx, store, resource, workspace.OperationForget, subject)
	if task.RecordAbsent(err) {
		var retryReady bool
		operationID, retryReady, resultErr = recoverFirstWorkspaceForget(ctx, store, resource, deps, intent, retry)
		if !retryReady {
			return operationID, true, resultErr
		}
		latest, err = actionselection.Latest(ctx, store, resource, workspace.OperationForget, subject)
	}
	if err != nil {
		return "", true, err
	}
	operationID = latest.Request().OperationID
	result, _, completionErr := wsresult.AcceptedOperation(ctx, store, latest)
	if completionErr == nil && result.Status == "succeeded" {
		return operationID, true, completeWorkspaceForgetOperation(ctx, resource, latest)
	}
	if wspending.PendingError(completionErr) {
		return operationID, true, errors.Join(completionErr, wssubmission.ScheduleExistingOperation(ctx, store, latest, deps), latest.Close())
	}
	// Only a resolved result may retire this helper; an unproven one may
	// still be its success.
	if !retry || !wsresult.Resolved(completionErr) {
		return operationID, true, errors.Join(completionErr, latest.Close())
	}
	if _, err := wsclosure.OperationClosed(ctx, latest); err != nil {
		return "", true, errors.Join(err, latest.Close())
	}
	if err := latest.Close(); err != nil {
		return "", true, err
	}
	operationID, resultErr = submitWorkspaceForget(ctx, store, resource, deps, intent, budget, false)
	return operationID, true, resultErr
}

func recoverFirstWorkspaceForget(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, intent forgetcontract.ForgetIntent, retry bool) (operationID string, retryReady bool, resultErr error) {
	operationID, resultErr = submitWorkspaceForget(ctx, store, resource, deps, intent, time.Duration(intent.BudgetNanos), true)
	if !retry || !wspending.PendingError(resultErr) {
		return operationID, false, resultErr
	}
	deadline, err := time.Parse(time.RFC3339Nano, intent.Deadline)
	if err != nil {
		return operationID, false, errors.Join(resultErr, err)
	}
	return operationID, !time.Now().Before(deadline), resultErr
}

func completeWorkspaceForgetOperation(ctx context.Context, resource *workspaceresource.Resource, operation *workspaceoperation.Operation) error {
	intent, err := resource.ForgetIntent(ctx)
	if err != nil {
		return errors.Join(err, operation.Close())
	}
	return errors.Join(resource.RecordForgotten(ctx, intent.OperationID), operation.Close())
}

func EnsureForgetIntent(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, budget time.Duration) (intent forgetcontract.ForgetIntent, resultErr error) {
	intent, err := resource.ForgetIntent(ctx)
	if !task.RecordAbsent(err) {
		return intent, err
	}
	intent, err = ForgetInventory(ctx, store, resource, budget)
	if err != nil {
		return intent, err
	}
	return intent, resource.RecordForgetIntent(ctx, intent)
}

func submitWorkspaceForget(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, intent forgetcontract.ForgetIntent, budget time.Duration, first bool) (operationID string, resultErr error) {
	subject, err := wsbinding.ForgetSubject(intent)
	if err != nil {
		return "", err
	}
	spec := wssubmission.OperationSpec{Purpose: wsbinding.ForgetPurpose(intent), Kind: workspace.OperationForget, Subject: subject, Budget: budget, Deadline: intent.Deadline}
	if !first {
		attempt, attemptErr := randomid.NewTaskID()
		if attemptErr != nil {
			return "", attemptErr
		}
		spec.Purpose, spec.Deadline = "forget-"+attempt+".json", ""
	}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, spec, nil)
	defer func() { resultErr = errors.Join(resultErr, wssubmission.CloseOperation(operation)) }()
	if operation != nil {
		operationID = operation.Request().OperationID
	}
	if err != nil {
		return operationID, err
	}
	return operationID, workspace.ErrPending
}
