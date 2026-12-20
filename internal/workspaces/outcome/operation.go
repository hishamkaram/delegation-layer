// Package outcome settles operation results for acting consumers before projecting their outcome.
package outcome

import (
	"context"
	"errors"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

// DescribeOperation projects operation's verdict for an acting caller: it
// settles the operation first, fencing an expired unlaunched one, reconciling
// its native closure or qualifying a checkpoint.
func DescribeOperation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, response *wsdescription.Description) (resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().WorkspaceID != resource.Request().WorkspaceID {
		return taskfault.ErrIdentityMismatch
	}
	if operation.Request().Kind == workspace.OperationCheckpoint {
		receipt, qualifyErr := qualification.QualifyCheckpoint(ctx, store, operation)
		return wsdescription.ProjectCheckpointOperation(receipt, qualifyErr, response)
	}
	result, _, err := wsresult.AcceptedOperation(ctx, store, operation)
	return wsdescription.ProjectResult(ctx, store, resource, operationID, result, err, response)
}

// OperationOutcome is the canonical completion verdict of one workspace
// operation: generic acceptance for existing kinds and strict qualification
// for a checkpoint, whose unavailable disposition is an operation failure.
func OperationOutcome(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) error {
	if operation.Request().Kind != workspace.OperationCheckpoint {
		_, _, err := wsresult.AcceptedOperation(ctx, store, operation)
		return err
	}
	receipt, err := qualification.QualifyCheckpoint(ctx, store, operation)
	if err != nil {
		return err
	}
	if receipt.Status != checkpointcontract.CheckpointCheckpointed {
		return wsresult.NewOperationError(receipt.OperationID, receipt.ReasonCode)
	}
	return nil
}
