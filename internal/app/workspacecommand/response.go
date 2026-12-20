package workspacecommand

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspaceoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func AfterClose(result controlresponse.Envelope, code int, prior error, a commandinput.Values, closeErr error) (controlresponse.Envelope, int, error) {
	if closeErr != nil {
		result, code, prior = commandfailure.AfterClose(result, code, prior, closeErr)
	} else if result.Workspace != nil {
		// The action or response already handled its own proof failure.
		return result, code, prior
	}
	if !errors.Is(prior, prooferr.ErrUncertainDurability) || a.WorkspaceAction == "list" {
		return result, code, prior
	}
	// Opening the resource may itself fail proof. In that case only the
	// validated request identifies this workspace and operation.
	operationID := a.WorkspaceOperationID
	if a.WorkspaceAction != "status" && result.Workspace != nil {
		operationID = result.Workspace.OperationID
	}
	return uncertainWorkspaceResponse(result, a.WorkspaceID, operationID, prior)
}

func Response(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return uncertainWorkspaceResponse(response, resource.Request().WorkspaceID, operationID, err)
	}
	responseContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	description, descriptionErr := workspacedescription.Describe(responseContext, resource)
	if operationID != "" {
		description.OperationID = operationID
		descriptionErr = errors.Join(descriptionErr, describeWorkspaceOperation(responseContext, store, resource, operationID, err, &description))
	}
	response.Workspace = &description
	return FinishResponse(responseContext, response, err, descriptionErr)
}

// describeWorkspaceOperation projects operationID into a command response.
// After a failed action the projection is a report: an acting description
// would re-enter the settlement or recovery that failure just stopped, such
// as a fence whose proof failed. A failed proof skips description altogether.
// A completed or purely pending action describes by acting. The description's
// restatement of the operation failure actionErr already reports is dropped;
// every other fault stays.
func describeWorkspaceOperation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, actionErr error, description *workspacedescription.Description) error {
	if actionErr != nil && !workspacepending.PendingError(actionErr) {
		return workspaceresult.WithoutRepeatedOperationFailure(workspacedescription.DescribeOperationReport(ctx, store, resource, operationID, description), actionErr)
	}
	return workspaceoutcome.DescribeOperation(ctx, store, resource, operationID, description)
}

func FinishResponse(ctx context.Context, response controlresponse.Envelope, actionErr, descriptionErr error) (controlresponse.Envelope, int, error) {
	if errors.Is(descriptionErr, prooferr.ErrUncertainDurability) || errors.Is(actionErr, prooferr.ErrUncertainDurability) {
		return uncertainWorkspaceResponse(response, response.Workspace.ID, response.Workspace.OperationID, workspaceResponseFailure(actionErr, descriptionErr))
	}
	if actionErr != nil && !workspacepending.PendingError(actionErr) {
		return commandfailure.Result(response, errors.Join(actionErr, descriptionErr), 1)
	}
	if descriptionErr != nil {
		if workspaceuse.Expired(ctx, descriptionErr) {
			response.Workspace = &workspacedescription.Description{ID: response.Workspace.ID, Isolation: "git-worktree", State: "undetermined", EvidenceState: "unknown"}
			return pendingWorkspaceCommandResponse(response)
		}
		return commandfailure.Result(response, workspaceResponseFailure(actionErr, descriptionErr), 1)
	}
	if actionErr != nil {
		return pendingWorkspaceCommandResponse(response)
	}
	return response, 0, nil
}

// The passive resource view can include the disputed operation's capture and
// artifacts. Rebuild from identities alone, including after a late close fault.
func uncertainWorkspaceResponse(response controlresponse.Envelope, id, operationID string, cause error) (controlresponse.Envelope, int, error) {
	response.ControlFact = nil
	response.Workspace = &workspacedescription.Description{
		ID: id, OperationID: operationID, Isolation: "git-worktree", State: "undetermined", EvidenceState: "unknown",
	}
	return commandfailure.Result(response, failureview.Fixed("Workspace durability is uncertain. Check workspace status with the same IDs. Do not repeat an action while its outcome is unknown.", prooferr.JoinOutcome(cause)), 1)
}

// workspaceResponseFailure composes a pending or busy action with a failure
// the response itself met afterwards. A failed proof leaves that provisional
// verdict unproven, so beside it only the response failure is reported;
// otherwise both are.
func workspaceResponseFailure(actionErr, responseErr error) error {
	if workspacepending.PendingError(actionErr) && errors.Is(responseErr, prooferr.ErrUncertainDurability) {
		return responseErr
	}
	return errors.Join(actionErr, responseErr)
}

func pendingWorkspaceCommandResponse(response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	response.Workspace.NextAction = "watch_workspace"
	return response, 3, nil
}
