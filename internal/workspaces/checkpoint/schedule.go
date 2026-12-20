// Package checkpoint owns checkpoint admission and recovery under the original scheduling cutoff.
package checkpoint

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// BeginOrdinaryCheckpoint authorizes and submits one finite checkpoint helper
// for an ordinary checkout selected by OrdinaryCheckpointSelection. It owns no
// workspace resource or reservation. The returned
// acknowledgement is authorized with the checkpoint ID once the immutable
// request is durable; ErrPending then reports the scheduled helper, and any
// other error leaves that same request for observation to redrive.
func BeginOrdinaryCheckpoint(ctx context.Context, store *taskdir.Store, deps wssubmission.OperationOptions, selection workspace.CheckpointSelection, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	if selection.Kind != workspace.CheckpointOrdinary || selection.CwdIdentity == nil {
		return ack, taskfault.ErrIdentityMismatch
	}
	if pathErr := wscheckout.RejectUnmanagedPath(selection.Cwd); pathErr != nil {
		return ack, pathErr
	}
	if identityErr := wscheckout.VerifyDirectoryIdentity(selection.Cwd, *selection.CwdIdentity); identityErr != nil {
		return ack, identityErr
	}
	control, cancel := wssubmission.Control(ctx, deps)
	defer cancel()
	intentID, err := randomid.NewTaskID()
	if err != nil {
		return ack, err
	}
	subject, err := wsbinding.CheckpointIntentSubject("", intentID, selection)
	if err != nil {
		return ack, err
	}
	spec := wssubmission.OperationSpec{Kind: workspace.OperationCheckpoint, Subject: subject, Budget: budget, Checkpoint: &selection}
	operation, err := wssubmission.OpenHelper(control, store, deps, "", spec)
	if err != nil {
		return ack, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	ack = wsacknowledgement.ConfirmedAction(operation.Request().OperationID)
	if err = wssubmission.ScheduleExistingOperation(control, store, operation, deps); err != nil {
		return ack, err
	}
	return ack, workspace.ErrPending
}

// BeginManagedCheckpoint authorizes one checkpoint of a managed workspace
// under its use owner, following verification: the durable request is
// reserved, then indexed by the resource, before its helper is enqueued.
func BeginManagedCheckpoint(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	if err := wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
		return ack, err
	}
	intentID, err := randomid.NewTaskID()
	if err != nil {
		return ack, err
	}
	selection := workspace.CheckpointSelection{Kind: workspace.CheckpointManaged}
	subject, err := wsbinding.CheckpointIntentSubject(resource.Request().WorkspaceID, intentID, selection)
	if err != nil {
		return ack, err
	}
	authorize := func(scheduling context.Context, operation *workspaceoperation.Operation) error {
		ack = wsacknowledgement.RequestedAction(operation.Request().OperationID)
		use := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: ack.OperationID(), SHA256: operation.Digest()}
		if _, reserveErr := resource.Reserve(scheduling, use); reserveErr != nil {
			return reserveErr
		}
		ack = wsacknowledgement.ConfirmedAction(ack.OperationID())
		return resource.RecordOperation(scheduling, operation.Request())
	}
	spec := wssubmission.OperationSpec{Purpose: wsbinding.CheckpointPurpose(intentID), Kind: workspace.OperationCheckpoint, Subject: subject, Budget: budget, Checkpoint: &selection}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, spec, authorize)
	defer func() { resultErr = errors.Join(resultErr, wssubmission.CloseOperation(operation)) }()
	if err != nil {
		return ack, err
	}
	return ack, workspace.ErrPending
}
