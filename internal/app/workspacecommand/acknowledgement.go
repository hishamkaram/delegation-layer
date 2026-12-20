package workspacecommand

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

func ActionResponse(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, action string, discard bool, ack workspaceacknowledgement.ActionAcknowledgement, response controlresponse.Envelope, actionErr error) (controlresponse.Envelope, int, error) {
	if action == "status" {
		return Response(ctx, store, resource, ack.OperationID(), response, actionErr)
	}
	requested := ack.OperationID()
	if errors.Is(actionErr, prooferr.ErrUncertainDurability) {
		return uncertainWorkspaceResponse(response, resource.Request().WorkspaceID, requested, actionErr)
	}
	responseContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	var ackErr error
	// A failed action is reported as it failed: its response never repeats
	// the acting acknowledgement, whose proof could fail again or block.
	if !ack.Authorized() && (actionErr == nil || workspacepending.PendingError(actionErr)) {
		ack, ackErr = workspaceacknowledgement.AcknowledgeAction(responseContext, store, resource, action, discard, requested)
		if errors.Is(ackErr, prooferr.ErrUncertainDurability) {
			return uncertainWorkspaceResponse(response, resource.Request().WorkspaceID, requested, workspaceResponseFailure(actionErr, ackErr))
		}
	}
	description, descriptionErr := workspacedescription.Describe(responseContext, resource)
	// A prior use may have its own helper. It is not the requested action.
	description.OperationID, description.Operation = ack.OperationID(), nil
	if ack.OperationID() != "" {
		descriptionErr = errors.Join(descriptionErr, describeWorkspaceOperation(responseContext, store, resource, ack.OperationID(), actionErr, &description))
	}
	response.Workspace = &description
	if ackErr != nil {
		if errors.Is(descriptionErr, prooferr.ErrUncertainDurability) {
			return uncertainWorkspaceResponse(response, resource.Request().WorkspaceID, requested, workspaceResponseFailure(actionErr, errors.Join(descriptionErr, ackErr)))
		}
		return commandfailure.Result(response, workspaceResponseFailure(actionErr, errors.Join(descriptionErr, ackErr)), 1)
	}
	return FinishAction(responseContext, response, action, ack, actionErr, descriptionErr)
}

func FinishAction(ctx context.Context, response controlresponse.Envelope, action string, ack workspaceacknowledgement.ActionAcknowledgement, actionErr, descriptionErr error) (controlresponse.Envelope, int, error) {
	result, code, cause := FinishResponse(ctx, response, actionErr, descriptionErr)
	if code == 3 {
		if ack.Authorized() {
			result.Workspace.NextAction = "watch_workspace"
			result.Workspace.OperationID = ack.OperationID()
		} else {
			result.Workspace.ReasonCode = "requested_action_not_authorized"
			result.Workspace.NextAction = "retry_" + action
			result.Workspace.OperationID, result.Workspace.Operation = "", nil
		}
	}
	return result, code, cause
}
