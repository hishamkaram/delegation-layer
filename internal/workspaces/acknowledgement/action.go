// Package acknowledgement derives action acknowledgements from the authoritative operation or resource record.
package acknowledgement

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	releasesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
)

// Authorization is derived from its durable owner before reading the view.
// This acknowledgement is not a second journal, and a read error is not a
// negative acknowledgement. OperationID names only a real, linked helper.
type ActionAcknowledgement struct {
	authorized  bool
	operationID string
}

// RequestedAction carries the caller's requested operation into its view. It
// grants no authorization; only a successful canonical journal read can do so.
func RequestedAction(operationID string) ActionAcknowledgement {
	return ActionAcknowledgement{operationID: operationID}
}

func (ack ActionAcknowledgement) Authorized() bool { return ack.authorized }

func (ack ActionAcknowledgement) OperationID() string { return ack.operationID }

// ConfirmedAction describes an action after its caller has committed the durable authorization.
// Acknowledgements are for presentation only. They never grant a submission or a reservation.
func ConfirmedAction(operationID string) ActionAcknowledgement {
	return ActionAcknowledgement{operationID: operationID, authorized: true}
}

func AcknowledgeAction(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, action string, discard bool, operationID string) (ActionAcknowledgement, error) {
	switch action {
	case "exec":
		return acknowledgeWorkspaceVerification(ctx, store, resource, operationID)
	case "release":
		authorized, err := ReleaseAcknowledged(ctx, resource, discard)
		return ActionAcknowledgement{authorized: authorized}, err
	case "forget":
		intent, err := resource.ForgetIntent(ctx)
		if task.RecordAbsent(err) {
			return ActionAcknowledgement{}, nil
		}
		if err != nil {
			return ActionAcknowledgement{}, err
		}
		if operationID != "" {
			if err = validateWorkspaceForgetHelper(ctx, store, resource, intent, operationID); err != nil {
				return ActionAcknowledgement{}, err
			}
		}
		return ActionAcknowledgement{authorized: true, operationID: operationID}, nil
	default:
		return ActionAcknowledgement{}, task.ErrInvalidPermit
	}
}

func acknowledgeWorkspaceVerification(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string) (ack ActionAcknowledgement, resultErr error) {
	if operationID == "" {
		return ack, nil
	}
	operation, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return ack, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().Kind != workspace.OperationVerify || operation.Request().WorkspaceID != resource.Request().WorkspaceID {
		return ack, taskfault.ErrIdentityMismatch
	}
	reservation, err := resource.LatestReservation(ctx)
	if task.RecordAbsent(err) {
		return ack, nil
	}
	if err != nil {
		return ack, err
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: operation.Digest()}
	if reservation.Subject == subject {
		ack = ActionAcknowledgement{authorized: true, operationID: operationID}
	}
	return ack, nil
}

// A release reservation is authorization even before its helper exists or its
// successful capture is projected into ReleaseRecord. A failed capture without
// explicit discard leaves the checkout usable and must not revive that action.
func ReleaseAcknowledged(ctx context.Context, resource *workspaceresource.Resource, discard bool) (bool, error) {
	if _, err := resource.Release(ctx); err == nil {
		return true, nil
	} else if !task.RecordAbsent(err) {
		return false, err
	}
	reservation, err := resource.LatestReservation(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if reservation.Subject.Kind != usecontract.SubjectOperation {
		return false, nil
	}
	action, err := resource.ReleaseAction(ctx, reservation.Subject)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if action.Discard != discard {
		return false, nil
	}
	closed, err := resource.ReservationClosed(ctx, reservation.Sequence)
	if task.RecordAbsent(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	receipt, err := releasesettlement.ClosedReceipt(ctx, resource, reservation, closed)
	if err != nil {
		return false, err
	}
	return receipt.Status == "captured" || action.Discard, nil
}

func validateWorkspaceForgetHelper(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, intent forgetcontract.ForgetIntent, operationID string) (resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().Subject.ID != intent.OperationID {
		return taskfault.ErrIdentityMismatch
	}
	return wsbinding.ValidateActionRequest(ctx, resource, operation.Request())
}
